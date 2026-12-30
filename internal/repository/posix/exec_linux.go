//go:build linux

package posix

import (
	"fmt"
	"os"
	"os/exec"
	osuser "os/user"
	"strconv"
	"syscall"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/pkg/env"
	"github.com/supanadit/ezx/pkg/fsx"
	"golang.org/x/sys/unix"
)

// EnableNoNewPrivs sets Linux PR_SET_NO_NEW_PRIVS on the current process so
// neither ezx nor any child it forks or execs can ever gain privileges via
// setuid/setgid binaries or file capabilities. It does not prevent root ezx
// from dropping privileges to a non-root user.
func EnableNoNewPrivs() error {
	return unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)
}

// DropPrivileges irreversibly switches the current process (ezx) to the
// requested user/group and locks PR_SET_NO_NEW_PRIVS. Intended for scripts
// that finish root-only initialization (e.g. chowning volumes) and want PID 1
// itself to run unprivileged for the rest of the container's lifetime.
func DropPrivileges(user, group string) error {
	if user == "" {
		return fmt.Errorf("dropPrivileges requires a non-empty user")
	}
	return dropPrivileges(user, group)
}

// ExecErr wraps an exec failure with the requested binary path so the operator
// can see which program could not be started. syscall.Exec returns a bare ENOENT
// for both a missing binary and a missing interpreter, which is impossible to
// diagnose without this context.
type ExecErr struct {
	Binary string
	Err    error
}

func (e *ExecErr) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("exec %q failed", e.Binary)
	}
	return fmt.Sprintf("exec %q: %v", e.Binary, e.Err)
}

func (e *ExecErr) Unwrap() error { return e.Err }

// BuildProcessEnv assembles the environment for a spawned or exec'd process:
// the parent environment filtered by the process's FilterEnv/FilterEnvPattern,
// with the process's additive Environment entries appended last so they
// override any inherited or filtered values.
func BuildProcessEnv(parentEnv []string, p domain.Process) ([]string, error) {
	base, err := env.Filter(parentEnv, p.FilterEnv, p.FilterEnvPattern)
	if err != nil {
		return nil, err
	}
	return append(base, p.Environment...), nil
}

// Exec replaces the current process image with the given process via
// syscall.Exec. The environment is built exactly as for a spawned process
// (filtering + additive entries apply identically). The caller (the
// supervisor) disappears and the target becomes PID 1.
//
// When the process declares a User, ezx drops privileges on itself (setgroups,
// setgid, setuid) before exec'ing — the same technique gosu/su-exec use. This
// keeps `user:` meaningful on exec nodes instead of silently running the
// application as root, and the target still becomes PID 1 (no wrapper process).
func Exec(p domain.Process, env []string) error {
	procEnv, err := BuildProcessEnv(env, p)
	if err != nil {
		return err
	}

	// Fail fast with an actionable message instead of a bare ENOENT.
	resolved, err := resolveBinary(p.BinaryPath)
	if err != nil {
		return &ExecErr{Binary: p.BinaryPath, Err: err}
	}

	if p.User != "" {
		if err := dropPrivileges(p.User, p.Group); err != nil {
			return &ExecErr{Binary: p.BinaryPath, Err: err}
		}
	}

	argv := append([]string{p.BinaryPath}, p.Arguments...)
	if err := syscall.Exec(resolved, argv, procEnv); err != nil {
		return &ExecErr{Binary: p.BinaryPath, Err: err}
	}
	return nil
}

// dropPrivileges irreversibly switches the calling process (ezx, PID 1) to the
// requested user/group. Order matters: supplementary groups, then gid, then
// uid — once setuid succeeds the process can no longer change its gid.
func dropPrivileges(user, group string) error {
	uid, gid, err := resolveCred(user, group)
	if err != nil {
		return err
	}
	if uid == 0 {
		// Root is the current identity; nothing to drop.
		return nil
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("cannot switch to user %q: ezx is not running as root", user)
	}

	gids, err := supplementaryGroups(user, gid)
	if err != nil {
		return err
	}
	if err := syscall.Setgroups(gids); err != nil {
		return fmt.Errorf("setgroups for %q: %w", user, err)
	}
	if err := syscall.Setgid(gid); err != nil {
		return fmt.Errorf("setgid(%d) for %q: %w", gid, user, err)
	}
	if err := syscall.Setuid(uid); err != nil {
		return fmt.Errorf("setuid(%d) for %q: %w", uid, user, err)
	}
	// Verify the drop actually took effect; a silent partial drop is worse than
	// a hard failure.
	if os.Geteuid() != uid || os.Getegid() != gid {
		return fmt.Errorf("privilege drop for %q did not take effect (uid=%d gid=%d)", user, os.Geteuid(), os.Getegid())
	}
	if err := EnableNoNewPrivs(); err != nil {
		return fmt.Errorf("set no_new_privs for %q: %w", user, err)
	}
	return nil
}

// supplementaryGroups returns the group list for a user (its primary gid plus
// every group it belongs to), so a dropped process keeps the access its account
// is granted. Falls back to just the primary gid when the lookup is
// unavailable.
func supplementaryGroups(user string, primaryGID int) ([]int, error) {
	if user == "" {
		return []int{primaryGID}, nil
	}
	u, err := osuser.Lookup(user)
	if err != nil {
		u, err = osuser.LookupId(user)
		if err != nil {
			return []int{primaryGID}, nil
		}
	}
	ids, err := u.GroupIds()
	if err != nil {
		return []int{primaryGID}, nil
	}
	out := make([]int, 0, len(ids)+1)
	hasPrimary := false
	for _, s := range ids {
		n, err := strconv.Atoi(s)
		if err != nil {
			continue
		}
		if n == primaryGID {
			hasPrimary = true
		}
		out = append(out, n)
	}
	if !hasPrimary {
		out = append([]int{primaryGID}, out...)
	}
	return out, nil
}

// ApplyCredential sets the process's runtime user/group (and supplementary
// groups) on the command when the process specifies a User.
func ApplyCredential(cmd *exec.Cmd, p domain.Process) error {
	if p.User == "" {
		return nil
	}
	uid, gid, err := resolveCred(p.User, p.Group)
	if err != nil {
		return err
	}
	gids, err := supplementaryGroups(p.User, gid)
	if err != nil {
		return err
	}
	groups := make([]uint32, 0, len(gids))
	for _, g := range gids {
		if g >= 0 {
			groups = append(groups, uint32(g))
		}
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Credential = &syscall.Credential{
		Uid:    uint32(uid),
		Gid:    uint32(gid),
		Groups: groups,
	}
	return nil
}

// SetProcessGroupLeader places the child in its own process group so signals
// can be forwarded to the group safely (pgid == child pid).
func SetProcessGroupLeader(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func resolveCred(user, group string) (uid, gid int, err error) {
	uid, err = fsx.ResolveUID(user)
	if err != nil {
		return 0, 0, fmt.Errorf("resolve user %q: %w", user, err)
	}
	if group != "" {
		gid, err = fsx.ResolveGID(group)
		if err != nil {
			return 0, 0, fmt.Errorf("resolve group %q: %w", group, err)
		}
		return uid, gid, nil
	}
	// Resolve the user's real primary GID from /etc/passwd when present; fall
	// back to gid == uid for numeric UIDs that have no passwd entry.
	if u, err := osuser.Lookup(user); err == nil {
		if g, err := strconv.Atoi(u.Gid); err == nil {
			return uid, g, nil
		}
	} else if u, err := osuser.LookupId(strconv.Itoa(uid)); err == nil {
		if g, err := strconv.Atoi(u.Gid); err == nil {
			return uid, g, nil
		}
	}
	return uid, uid, nil
}

// resolveBinary reports whether the binary exists and is executable, without
// executing it. It mirrors exec.LookPath for bare names.
func resolveBinary(binary string) (string, error) {
	if binary == "" {
		return "", fmt.Errorf("empty binary path")
	}
	path, err := exec.LookPath(binary)
	if err != nil {
		return "", err
	}
	return path, nil
}

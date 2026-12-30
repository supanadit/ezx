//go:build linux

package posix

import (
	"os"
	"os/exec"
	osuser "os/user"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/supanadit/ezx/domain"
)

func TestBuildProcessEnv_FilterAndAppend(t *testing.T) {
	parent := []string{"KEEP=1", "DROP=2", "OVERRIDE=old"}
	p := domain.Process{
		FilterEnv:   []string{"DROP"},
		Environment: []string{"OVERRIDE=new", "ADDED=3"},
	}
	got, err := BuildProcessEnv(parent, p)
	if err != nil {
		t.Fatalf("BuildProcessEnv: %v", err)
	}
	// repository.Filter removes only DROP; the additive OVERRIDE=new is appended after
	// the inherited OVERRIDE=old (later entries win in exec semantics).
	want := []string{"KEEP=1", "OVERRIDE=old", "OVERRIDE=new", "ADDED=3"}
	if len(got) != len(want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("env[%d] = %q, want %q (full: %v)", i, got[i], want[i], got)
		}
	}
}

func TestBuildProcessEnv_NoFilter(t *testing.T) {
	parent := []string{"A=1", "B=2"}
	p := domain.Process{Environment: []string{"C=3"}}
	got, err := BuildProcessEnv(parent, p)
	if err != nil {
		t.Fatalf("BuildProcessEnv: %v", err)
	}
	want := []string{"A=1", "B=2", "C=3"}
	if len(got) != len(want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
}

func TestApplyCredential_NoUserNoop(t *testing.T) {
	cmd := &exec.Cmd{}
	if err := ApplyCredential(cmd, domain.Process{}); err != nil {
		t.Fatalf("ApplyCredential with no user: %v", err)
	}
	if cmd.SysProcAttr != nil {
		t.Fatalf("SysProcAttr should be nil when no user, got %+v", cmd.SysProcAttr)
	}
}

func TestApplyCredential_NumericUser(t *testing.T) {
	// Numeric UID/GID resolve without touching /etc/passwd or /etc/group.
	cmd := &exec.Cmd{}
	p := domain.Process{User: "1000", Group: "1000"}
	if err := ApplyCredential(cmd, p); err != nil {
		t.Fatalf("ApplyCredential: %v", err)
	}
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.Credential == nil {
		t.Fatalf("expected SysProcAttr.Credential, got %+v", cmd.SysProcAttr)
	}
	if cmd.SysProcAttr.Credential.Uid != 1000 || cmd.SysProcAttr.Credential.Gid != 1000 {
		t.Fatalf("credential = %+v, want uid/gid 1000", cmd.SysProcAttr.Credential)
	}
}

func TestApplyCredential_UserOnlyDefaultsGidToUid(t *testing.T) {
	cmd := &exec.Cmd{}
	p := domain.Process{User: "1000"}
	if err := ApplyCredential(cmd, p); err != nil {
		t.Fatalf("ApplyCredential: %v", err)
	}
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.Credential == nil {
		t.Fatalf("expected SysProcAttr.Credential, got %+v", cmd.SysProcAttr)
	}
	if cmd.SysProcAttr.Credential.Uid != 1000 || cmd.SysProcAttr.Credential.Gid != 1000 {
		t.Fatalf("credential = %+v, want uid=gid=1000", cmd.SysProcAttr.Credential)
	}
}

func TestSetProcessGroupLeader(t *testing.T) {
	cmd := &exec.Cmd{}
	SetProcessGroupLeader(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid {
		t.Fatalf("expected Setpgid=true, got %+v", cmd.SysProcAttr)
	}
	// Idempotent: preserves existing SysProcAttr.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: false}
	SetProcessGroupLeader(cmd)
	if !cmd.SysProcAttr.Setpgid {
		t.Fatalf("Setpgid should be true after second call")
	}
}

func TestResolveCred_Numeric(t *testing.T) {
	uid, gid, err := resolveCred("1000", "1000")
	if err != nil || uid != 1000 || gid != 1000 {
		t.Fatalf("resolveCred(1000,1000) = %d,%d,%v; want 1000,1000,nil", uid, gid, err)
	}
	// Group omitted -> gid defaults to uid.
	uid, gid, err = resolveCred("1000", "")
	if err != nil || uid != 1000 || gid != 1000 {
		t.Fatalf("resolveCred(1000,\"\") = %d,%d,%v; want 1000,1000,nil", uid, gid, err)
	}
}

func TestSupplementaryGroups(t *testing.T) {
	// Empty user returns primaryGID only.
	got, err := supplementaryGroups("", 42)
	if err != nil || !slices.Equal(got, []int{42}) {
		t.Fatalf("supplementaryGroups(\"\", 42) = %v, %v; want [42], nil", got, err)
	}

	// Unknown user falls back to primaryGID.
	got, err = supplementaryGroups("ezx-nonexistent-user-xyz", 42)
	if err != nil || !slices.Equal(got, []int{42}) {
		t.Fatalf("supplementaryGroups(unknown, 42) = %v, %v; want [42], nil", got, err)
	}

	// Looking up the current user by name and by UID includes all reported groups
	// (previously short-circuited to [primaryGID] when u.Uid == os.Getuid()) as well
	// as the explicit primaryGID.
	cur, err := osuser.Current()
	if err != nil {
		t.Skipf("osuser.Current unavailable: %v", err)
	}
	wantIDs, err := cur.GroupIds()
	if err != nil {
		t.Skipf("GroupIds unavailable: %v", err)
	}
	for _, lookup := range []string{cur.Username, cur.Uid} {
		gids, err := supplementaryGroups(lookup, 99999)
		if err != nil {
			t.Fatalf("supplementaryGroups(%q, 99999): %v", lookup, err)
		}
		if !slices.Contains(gids, 99999) {
			t.Fatalf("supplementaryGroups(%q, 99999) = %v; missing primaryGID 99999", lookup, gids)
		}
		for _, s := range wantIDs {
			n, err := strconv.Atoi(s)
			if err != nil {
				continue
			}
			if !slices.Contains(gids, n) {
				t.Fatalf("supplementaryGroups(%q, 99999) = %v; missing group %d", lookup, gids, n)
			}
		}
	}
}

func TestEnableNoNewPrivs(t *testing.T) {
	// PR_SET_NO_NEW_PRIVS is per-thread and Go goroutines migrate between OS
	// threads. Pin this goroutine so the prctl and the status read observe the
	// same thread, and read that thread's own status.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if err := EnableNoNewPrivs(); err != nil {
		t.Fatalf("EnableNoNewPrivs: %v", err)
	}
	path := "/proc/self/task/" + strconv.Itoa(syscall.Gettid()) + "/status"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("%s unavailable: %v", path, err)
	}
	if !strings.Contains(string(data), "NoNewPrivs:\t1") {
		t.Fatalf("expected NoNewPrivs:\\t1 in %s", path)
	}
}

func TestResolveCred_PasswdPrimaryGIDAndGroups(t *testing.T) {
	cur, err := osuser.Current()
	if err != nil {
		t.Skipf("osuser.Current unavailable: %v", err)
	}
	wantUID, err := strconv.Atoi(cur.Uid)
	if err != nil {
		t.Skip(err)
	}
	wantGID, err := strconv.Atoi(cur.Gid)
	if err != nil {
		t.Skip(err)
	}

	uid, gid, err := resolveCred(cur.Username, "")
	if err != nil {
		t.Fatalf("resolveCred(%q, \"\"): %v", cur.Username, err)
	}
	if uid != wantUID || gid != wantGID {
		t.Fatalf("resolveCred(%q, \"\") = (%d, %d), want (%d, %d)", cur.Username, uid, gid, wantUID, wantGID)
	}

	cmd := &exec.Cmd{}
	if err := ApplyCredential(cmd, domain.Process{User: cur.Username}); err != nil {
		t.Fatalf("ApplyCredential: %v", err)
	}
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.Credential == nil {
		t.Fatal("expected Credential to be populated")
	}
	if !slices.Contains(cmd.SysProcAttr.Credential.Groups, uint32(wantGID)) {
		t.Fatalf("Credential.Groups = %v, want primary GID %d", cmd.SysProcAttr.Credential.Groups, wantGID)
	}
}

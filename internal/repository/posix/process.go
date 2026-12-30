package posix

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"

	"github.com/supanadit/ezx/domain"
)

// maxCaptureBytes caps one captured stream; beyond it the buffer is truncated
// and captureMarker appended.
const (
	maxCaptureBytes = 1 << 20 // 1 MiB
	captureMarker   = "\n[ezx: output truncated at 1MiB]\n"
)

// ProcessRepository is the local-OS handle to a single process. Tree-walk and
// lifecycle orchestration live in internal/workers.
type ProcessRepository struct {
	node       domain.ProcessNode
	cmd        *exec.Cmd
	done       chan struct{}
	start      bool
	reaper     *Reaper
	usedReaper bool
	code       int

	// doneMu guards doneClosed (closed exactly once by closeDoneOnce).
	doneMu     sync.Mutex
	doneClosed bool

	// stdoutBuf/stderrBuf buffer output under LogDestCapture.
	stdoutBuf bytes.Buffer
	stderrBuf bytes.Buffer

	// fileWriters holds the rotating writers keyed by path; streams sharing a
	// path share one writer so interleaving stays coherent (D7).
	fileWriters map[string]io.WriteCloser
	fileMu      sync.Mutex
}

// NewProcessRepository creates a handle for the given ProcessNode, reaping its
// exit through the shared reaper (nil disables reaper-based waiting and falls
// back to local cmd.Wait). It has not been started yet.
func NewProcessRepository(node domain.ProcessNode, reaper *Reaper) *ProcessRepository {
	return &ProcessRepository{
		node:   node,
		done:   make(chan struct{}),
		reaper: reaper,
	}
}

// Start launches the configured process. It applies the process's
// FilterEnv/FilterEnvPattern to the supplied parent environment, then appends
// its additive Environment entries. Arguments are supplied by the caller (the
// supervisor), so this stays a thin one-process adapter.
func (s *ProcessRepository) Start(ctx context.Context, env []string, lc domain.LogConfig) (retErr error) {
	if s.start {
		return nil
	}
	s.start = true
	launched := false
	defer func() {
		if retErr != nil && !launched {
			s.closeFileWriters()
			s.closeDoneOnce()
		}
	}()

	// A callback-only node has no process: oneshot marks it done at once, a
	// regular node stays blocked (keepalive).
	if s.node.Process.BinaryPath == "" {
		if s.node.Oneshot {
			close(s.done)
		}
		return nil
	}

	procEnv, err := BuildProcessEnv(env, s.node.Process)
	if err != nil {
		return err
	}

	// Deliberately NOT exec.CommandContext: its watcher SIGKILLs the child on
	// ctx done, which destroys cooperative drain (signal -> timeout -> kill),
	// defeats caller timeouts, and leaks a goroutine because the shared reaper,
	// not cmd.Wait, is the waiter. ctx stays for the Port contract.
	_ = ctx
	cmd := exec.Command(s.node.Process.BinaryPath, s.node.Process.Arguments...)
	// An empty environment inherits the parent's (exec.Cmd semantics); without
	// this, start([]) spawns a child with no PATH.
	if len(procEnv) == 0 {
		cmd.Env = nil
	} else {
		cmd.Env = procEnv
	}
	cmd.Dir = s.node.Process.WorkingDir
	if err := ApplyCredential(cmd, s.node.Process); err != nil {
		return err
	}
	SetProcessGroupLeader(cmd)

	// A file-backed destination requires a target path (defensive check; the
	// chain validator already fails fast on this).
	if (lc.Stdout == domain.LogDestFile || lc.Stderr == domain.LogDestFile) && lc.FilePath == "" {
		return fmt.Errorf("log destination %q requires filePath", domain.LogDestFile)
	}

	out, err := s.streamWriter(lc, lc.Stdout, &s.stdoutBuf, false)
	if err != nil {
		return err
	}
	errOut, err := s.streamWriter(lc, lc.Stderr, &s.stderrBuf, true)
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = out, errOut

	if err := cmd.Start(); err != nil {
		return err
	}
	launched = true
	s.cmd = cmd

	// Reap through the shared reaper when available (avoids racing wait4), else
	// a local cmd.Wait. Writers close before done fires so Wait() sees them
	// drained; the pipe-backed writer keeps the fd out of the child.
	var ch chan procExit
	if s.reaper != nil {
		ch = s.reaper.Register(cmd.Process.Pid)
	}
	if ch != nil {
		s.usedReaper = true
		go func() {
			exit, ok := <-ch
			if ok {
				s.code = exit.code
			}
			s.closeFileWriters()
			close(s.done)
		}()
	} else {
		go func() {
			_ = cmd.Wait()
			s.closeFileWriters()
			close(s.done)
		}()
	}

	return nil
}

// streamWriter resolves one stream's destination: discard (nil), the capture
// buffer, stdout/stderr, or the shared rotating file writer.
func (s *ProcessRepository) streamWriter(lc domain.LogConfig, dest domain.LogDest, buf *bytes.Buffer, isStderr bool) (io.Writer, error) {
	switch dest {
	case domain.LogDestDiscard:
		return nil, nil
	case domain.LogDestCapture:
		return &cappedWriter{buf: buf}, nil
	case domain.LogDestFile:
		w, err := s.resolveFileWriter(lc.FilePath, lc.MaxBytes, lc.MaxBackups, lc.Compress)
		if err != nil {
			s.closeFileWriters()
		}
		return w, err
	case domain.LogDestStdout:
		if isStderr {
			return os.Stderr, nil
		}
		return os.Stdout, nil
	default:
		if isStderr {
			return os.Stderr, nil
		}
		return os.Stdout, nil
	}
}

// Wait blocks until the process exits and returns its exit code.
func (s *ProcessRepository) Wait() (int, error) {
	<-s.done
	if s.node.Process.BinaryPath == "" {
		return 0, nil
	}
	if s.usedReaper {
		// The reaper recorded the authoritative exit code (it reaps via
		// wait4). ProcessState is unpopulated because cmd.Wait was never
		// called, so fall back to s.code rather than ExitCode() which would
		// return -1 even for a clean exit-0 process.
		return s.code, nil
	}
	if s.cmd == nil {
		return -1, nil
	}
	return s.cmd.ProcessState.ExitCode(), nil
}

// Signal sends a signal to the process.
func (s *ProcessRepository) Signal(sig os.Signal) error {
	if s.cmd == nil || s.cmd.Process == nil {
		return nil
	}
	return s.cmd.Process.Signal(sig)
}

// Kill force-terminates the process. For callback-only nodes (empty
// BinaryPath, no real process), closing done is enough to unblock drain.
func (s *ProcessRepository) Kill() error {
	if s.cmd == nil || s.cmd.Process == nil {
		// No process spawned — ensure done is closed so drain unblocks.
		s.closeDoneOnce()
		return nil
	}
	return s.cmd.Process.Kill()
}

// PID returns the running process's PID, or 0 if not started.
func (s *ProcessRepository) PID() int {
	if s.cmd == nil || s.cmd.Process == nil {
		return 0
	}
	return s.cmd.Process.Pid
}

// Done closes when the process exits.
func (s *ProcessRepository) Done() <-chan struct{} {
	return s.done
}

// Output returns the captured stdout and stderr for a process started with
// LogDestCapture. Empty strings when capture was not requested.
func (s *ProcessRepository) Output() (stdout, stderr string) {
	return s.stdoutBuf.String(), s.stderrBuf.String()
}

// resolveFileWriter returns the shared rotating writer for path, creating it on
// first use. stdout+stderr routing to the same path share one writer (D7).
func (s *ProcessRepository) resolveFileWriter(path string, maxBytes int64, maxBackups int, compress bool) (io.WriteCloser, error) {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	if s.fileWriters == nil {
		s.fileWriters = make(map[string]io.WriteCloser)
	}
	if w, ok := s.fileWriters[path]; ok {
		return w, nil
	}
	w, err := newRotatingFileWriter(path, maxBytes, maxBackups, compress)
	if err != nil {
		return nil, err
	}
	s.fileWriters[path] = w
	return w, nil
}

// closeFileWriters closes every file writer opened for this process. Called on
// process exit (done fires) and on Start() error paths to avoid fd leaks.
func (s *ProcessRepository) closeFileWriters() {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	for path, w := range s.fileWriters {
		_ = w.Close()
		delete(s.fileWriters, path)
	}
}

// closeDoneOnce closes s.done exactly once. Used by Kill/Signal for
// callback-only nodes that have no real process — closing done unblocks
// drain during shutdown.
func (s *ProcessRepository) closeDoneOnce() {
	s.doneMu.Lock()
	defer s.doneMu.Unlock()
	if !s.doneClosed {
		close(s.done)
		s.doneClosed = true
	}
}

// cappedWriter writes into a bytes.Buffer up to maxCaptureBytes, then truncates
// and appends a marker so unbounded process output cannot exhaust memory.
type cappedWriter struct {
	buf *bytes.Buffer
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	free := maxCaptureBytes - w.buf.Len()
	if free > 0 {
		n := len(p)
		if n > free {
			n = free
		}
		w.buf.Write(p[:n])
		if n < len(p) {
			w.truncate()
		}
	}
	return len(p), nil
}

// truncate keeps the first maxCaptureBytes of the buffer and appends a marker
// indicating output was cut.
func (w *cappedWriter) truncate() {
	keep := maxCaptureBytes - len(captureMarker)
	if keep < 0 {
		keep = 0
	}
	w.buf.Truncate(keep)
	w.buf.WriteString(captureMarker)
	if w.buf.Len() > maxCaptureBytes {
		w.buf.Truncate(maxCaptureBytes)
	}
}

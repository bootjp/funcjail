//go:build darwin

package funcjail

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
)

// Seatbelt is provided by macOS. system.sb supplies its system read rules.
const sandboxProfile = `
(version 1)
(deny default)
(import "system.sb")
(deny network*)
(deny process-fork)
(deny file-write*)
(allow file-write* (literal "/dev/null"))
(allow file-read* (literal %s))
(allow process-exec (literal %s))
(allow signal (target self))
`

func (s *Sandbox) workerCommand(ctx context.Context) (*exec.Cmd, func(), error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return nil, nil, err
	}
	tempDir, err := filepath.Abs(os.TempDir())
	if err != nil {
		return nil, nil, fmt.Errorf("resolve worker temporary directory: %w", err)
	}
	scratch, err := os.MkdirTemp(tempDir, "go-sandbox-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.Remove(scratch) }
	resolved, err := filepath.EvalSymlinks(scratch)
	if err != nil {
		cleanup()
		return nil, nil, err
	}

	profile := fmt.Sprintf(sandboxProfile, strconv.Quote(executable), strconv.Quote(executable))
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", "-p", profile, executable)
	cmd.Env = []string{"TMPDIR=" + resolved}
	cmd.Dir = resolved
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		} else {
			return err
		}
	}
	return cmd, cleanup, nil
}

func prepareWorker() error { return applyWorkerLimits() }

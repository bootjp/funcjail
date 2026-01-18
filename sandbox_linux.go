//go:build linux

package sandbox

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// Run implementation (for Linux)
func (s *Sandbox) Run(name string, input []byte) ([]byte, error) {
	selfExe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("failed to get executable: %v", err)
	}

	jailDir, err := os.MkdirTemp("", "sandbox_jail_*")
	if err != nil {
		return nil, fmt.Errorf("failed to create jail dir: %v", err)
	}
	defer os.Remove(jailDir)

	if err := setupJailFS(jailDir); err != nil {
		return nil, fmt.Errorf("failed to set up jail fs: %v", err)
	}
	defer teardownJailFS(jailDir)

	cmd := exec.Command(selfExe)
	envExtras := map[string]string{
		"SANDBOX_WORKER": "1",
		"SANDBOX_FUNC":   name,
		"SANDBOX_JAIL":   jailDir,
	}
	if s.config.MemoryLimitBytes > 0 {
		envExtras["SANDBOX_MEM"] = fmt.Sprintf("%d", s.config.MemoryLimitBytes)
	}
	if s.config.MaxProcesses > 0 {
		envExtras["SANDBOX_MAXPROC"] = fmt.Sprintf("%d", s.config.MaxProcesses)
	}
	cmd.Env = minimalEnv(envExtras)

	stdin, _ := cmd.StdinPipe()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	// Note: This field is Linux-specific, so it is only recognized during Linux builds.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: syscall.CLONE_NEWUSER |
			syscall.CLONE_NEWNS |
			syscall.CLONE_NEWPID |
			syscall.CLONE_NEWNET |
			syscall.CLONE_NEWIPC |
			syscall.CLONE_NEWUTS,

		UidMappings: []syscall.SysProcIDMap{
			{ContainerID: 0, HostID: os.Getuid(), Size: 1},
		},
		GidMappings: []syscall.SysProcIDMap{
			{ContainerID: 0, HostID: os.Getgid(), Size: 1},
		},
		// Avoid setgroups error on newer kernels.
		GidMappingsEnableSetgroups: false,
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("sandbox start error: %v", err)
	}

	go func() {
		defer stdin.Close()
		stdin.Write(input)
	}()

	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("execution error: %v, stderr: %s", err, stderr.String())
	}

	return stdout.Bytes(), nil
}

// Worker implementation (for Linux)
func runWorker() {
	runtime.GOMAXPROCS(1)

	// Best-effort: prevent gaining new privileges inside the user namespace.
	_ = unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)

	jailDir := os.Getenv("SANDBOX_JAIL")
	if err := syscall.Chdir(jailDir); err != nil {
		fatal(err)
	}
	if err := syscall.Chroot("."); err != nil {
		fatal(err)
	}
	if err := syscall.Chdir("/"); err != nil {
		fatal(err)
	}

	applyLimitsFromEnv()

	funcName := os.Getenv("SANDBOX_FUNC")
	fn, ok := getFunc(funcName)
	if !ok {
		fatal(fmt.Errorf("function not found: %s", funcName))
	}

	inputData, err := io.ReadAll(os.Stdin)
	if err != nil {
		fatal(err)
	}

	outputData, err := fn(inputData)
	if err != nil {
		fatal(err)
	}

	os.Stdout.Write(outputData)
	os.Exit(0)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "Sandbox Error: %v\n", err)
	os.Exit(1)
}

func minimalEnv(extra map[string]string) []string {
	env := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/tmp",
		"LANG=C",
	}
	for k, v := range extra {
		env = append(env, fmt.Sprintf("%s=%s", k, v))
	}
	return env
}

func applyLimitsFromEnv() {
	if m := os.Getenv("SANDBOX_MEM"); m != "" {
		if v, err := strconv.ParseUint(m, 10, 64); err == nil && v > 0 {
			lim := unix.Rlimit{Cur: v, Max: v}
			// Best-effort: address space and data segment.
			_ = unix.Setrlimit(unix.RLIMIT_AS, &lim)
			_ = unix.Setrlimit(unix.RLIMIT_DATA, &lim)
			_ = unix.Setrlimit(unix.RLIMIT_RSS, &lim)
		}
	}
	if p := os.Getenv("SANDBOX_MAXPROC"); p != "" {
		if v, err := strconv.ParseUint(p, 10, 64); err == nil && v > 0 {
			lim := unix.Rlimit{Cur: v, Max: v}
			_ = unix.Setrlimit(unix.RLIMIT_NPROC, &lim)
		}
	}
}

func setupJailFS(jailDir string) error {
	// Minimal /dev for Go runtime and general IO.
	devDir := filepath.Join(jailDir, "dev")
	if err := os.MkdirAll(devDir, 0o755); err != nil {
		return err
	}
	binds := []struct {
		src string
		dst string
	}{
		{"/dev/null", "null"},
		{"/dev/zero", "zero"},
		{"/dev/urandom", "urandom"},
	}
	for _, b := range binds {
		target := filepath.Join(devDir, b.dst)
		if _, err := os.Stat(target); os.IsNotExist(err) {
			if f, err := os.Create(target); err == nil {
				f.Close()
			} else {
				return err
			}
		}
		if err := syscall.Mount(b.src, target, "", syscall.MS_BIND, ""); err != nil {
			return fmt.Errorf("bind %s: %w", b.src, err)
		}
	}

	// Provide a writable /tmp isolated inside the jail.
	if err := os.MkdirAll(filepath.Join(jailDir, "tmp"), 0o777); err != nil {
		return err
	}
	return nil
}

func teardownJailFS(jailDir string) {
	// Best-effort unmount to avoid leaking mounts.
	for _, p := range []string{"dev/null", "dev/zero", "dev/urandom"} {
		_ = syscall.Unmount(filepath.Join(jailDir, p), 0)
	}
}

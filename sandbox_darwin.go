//go:build darwin

package sandbox

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"text/template"

	"golang.org/x/sys/unix"
)

// macOS Sandbox Profile (Scheme format)
// Base on system.sb but prohibit dangerous operations (network, arbitrary file writes).
// Write permission to temporary directories is required for the Go runtime to operate.
const sandboxProfileTemplate = `
(version 1)
(deny default)
(import "system.sb")

;; Block network
(deny network*)

;; Default deny file writes (overrides system.sb permissions)
(deny file-write*)

;; Allow only necessary writes
(allow file-write*
    (literal "/dev/stdout")
    (literal "/dev/stderr")
    (literal "/dev/null")
    (literal "/dev/zero")
    (literal "/dev/urandom")
    (subpath "/tmp")
    (subpath "/private/tmp")
    (subpath "/var/folders")) ;; macOS temporary directories

;; Reading is widely allowed by system.sb,
;; but explicit permission is sometimes required for self-process execution
(allow file-read* (literal "{{.ExePath}}"))
(allow process-exec (literal "{{.ExePath}}"))

;; Allow signals
(allow signal (target self))
`

// Run implementation (for macOS)
func (s *Sandbox) Run(name string, input []byte) ([]byte, error) {
	selfExe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("failed to get executable: %v", err)
	}
	// macOS /var is often a symlink to /private/var,
	// which causes sandbox path matching to fail, so resolve to real path.
	selfExe, err = filepath.EvalSymlinks(selfExe)
	if err != nil {
		return nil, fmt.Errorf("failed to eval symlinks for executable: %v", err)
	}

	// Create profile
	var profileBuf bytes.Buffer
	tmpl := template.Must(template.New("profile").Parse(sandboxProfileTemplate))
	if err := tmpl.Execute(&profileBuf, map[string]string{"ExePath": selfExe}); err != nil {
		return nil, fmt.Errorf("failed to create profile: %v", err)
	}

	// Check for sandbox-exec
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		return nil, fmt.Errorf("sandbox-exec not found: %v", err)
	}

	// Execute self via sandbox-exec command
	cmd := exec.Command("sandbox-exec", "-p", profileBuf.String(), selfExe)

	// Set worker flag while inheriting environment variables
	envExtras := map[string]string{
		"SANDBOX_WORKER": "1",
		"SANDBOX_FUNC":   name,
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

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("sandbox start error: %v", err)
	}

	// Send input
	go func() {
		defer stdin.Close()
		if _, err := stdin.Write(input); err != nil {
			return
		}
	}()

	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("execution error: %v, stderr: %s", err, stderr.String())
	}

	return stdout.Bytes(), nil
}

// Worker implementation (for macOS)
func runWorker() {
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

	_, _ = os.Stdout.Write(outputData)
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
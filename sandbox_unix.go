//go:build linux || darwin

package funcjail

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

func makeWorkerTempDir() (string, error) {
	base := os.TempDir()
	if !filepath.IsAbs(base) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("find worker working directory: %w", err)
		}
		// A logical PWD can contain symlinks. Resolve it before interpreting
		// a relative TMPDIR, and keep ".." intact until links are resolved.
		cwd, err = filepath.EvalSymlinks(cwd)
		if err != nil {
			return "", fmt.Errorf("resolve worker working directory: %w", err)
		}
		base = cwd + string(os.PathSeparator) + base
	}
	base, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", fmt.Errorf("resolve worker temporary directory: %w", err)
	}
	return os.MkdirTemp(base, "go-sandbox-")
}

func applyWorkerLimits() error {
	for _, entry := range []struct {
		name     string
		resource int
		optional bool
	}{
		{"SANDBOX_MEM", unix.RLIMIT_AS, true},
		{"SANDBOX_MAXPROC", unix.RLIMIT_NPROC, false},
	} {
		value, err := strconv.ParseUint(os.Getenv(entry.name), 10, 64)
		if err != nil || (value == 0 && !entry.optional) {
			return fmt.Errorf("invalid worker limit %s", entry.name)
		}
		if value == 0 {
			continue
		}
		var existing unix.Rlimit
		if err := unix.Getrlimit(entry.resource, &existing); err != nil {
			return fmt.Errorf("read worker limit %s: %w", entry.name, err)
		}
		limit := clampWorkerLimit(existing, value)
		if limit == existing {
			continue
		}
		if err := unix.Setrlimit(entry.resource, &limit); err != nil {
			return fmt.Errorf("set worker limit %s: %w", entry.name, err)
		}
	}
	return nil
}

// Preserve stricter inherited soft and hard limits independently.
func clampWorkerLimit(inherited unix.Rlimit, requested uint64) unix.Rlimit {
	hard := min(inherited.Max, requested)
	return unix.Rlimit{Cur: min(inherited.Cur, hard), Max: hard}
}

func workerResultPipe() *os.File {
	const fd = 3 // First subprocess ExtraFiles descriptor.
	unix.CloseOnExec(fd)
	return os.NewFile(fd, "sandbox-result")
}

//go:build linux || darwin

package funcjail

import (
	"fmt"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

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
		limit := unix.Rlimit{Cur: value, Max: value}
		var existing unix.Rlimit
		if err := unix.Getrlimit(entry.resource, &existing); err != nil {
			return fmt.Errorf("read worker limit %s: %w", entry.name, err)
		}
		// Preserve a tighter inherited hard limit.
		if existing.Max < limit.Max {
			limit.Cur, limit.Max = existing.Max, existing.Max
		}
		if err := unix.Setrlimit(entry.resource, &limit); err != nil {
			return fmt.Errorf("set worker limit %s: %w", entry.name, err)
		}
	}
	return nil
}

func workerResultPipe() *os.File {
	const fd = 3 // First subprocess ExtraFiles descriptor.
	unix.CloseOnExec(fd)
	return os.NewFile(fd, "sandbox-result")
}

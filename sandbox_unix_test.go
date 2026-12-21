//go:build linux || darwin

package funcjail

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestClampWorkerLimit(t *testing.T) {
	inherited := unix.Rlimit{Cur: 8, Max: 64}
	for _, tc := range []struct {
		requested uint64
		expected  unix.Rlimit
	}{
		{32, unix.Rlimit{Cur: 8, Max: 32}},
		{128, inherited},
		{4, unix.Rlimit{Cur: 4, Max: 4}},
	} {
		if got := clampWorkerLimit(inherited, tc.requested); got != tc.expected {
			t.Errorf("clampWorkerLimit(%+v, %d) = %+v, want %+v", inherited, tc.requested, got, tc.expected)
		}
	}
}

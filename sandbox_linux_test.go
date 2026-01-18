//go:build linux

package sandbox

import (
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func ensureLinuxSupported(t *testing.T) {
	t.Helper()
	name := "probe_" + t.Name()
	Register(name, func(data []byte) ([]byte, error) { return data, nil })
	sb := New(Config{MemoryLimitBytes: 64 << 20})
	if _, err := sb.Run(name, []byte("ok")); err != nil {
		if strings.Contains(err.Error(), "operation not permitted") ||
			strings.Contains(err.Error(), "permission denied") {
			t.Skipf("user namespaces or mounts not permitted on this kernel: %v", err)
		}
		t.Fatalf("sandbox probe failed: %v", err)
	}
}

func TestEnvIsStripped(t *testing.T) {
	ensureLinuxSupported(t)
	os.Setenv("SECRET_TOKEN", "super-secret")
	defer os.Unsetenv("SECRET_TOKEN")

	name := "envcheck"
	Register(name, func(data []byte) ([]byte, error) {
		if v := os.Getenv("SECRET_TOKEN"); v != "" {
			return nil, errors.New("secret env leaked into sandbox")
		}
		return []byte("ok"), nil
	})

	sb := New(Config{})
	if _, err := sb.Run(name, nil); err != nil {
		t.Fatalf("sandbox env check failed: %v", err)
	}
}

func TestChrootBlocksHostFiles(t *testing.T) {
	ensureLinuxSupported(t)

	name := "fileread"
	Register(name, func(data []byte) ([]byte, error) {
		if _, err := os.ReadFile("/etc/hosts"); err == nil {
			return nil, errors.New("read /etc/hosts succeeded unexpectedly")
		}
		return []byte("ok"), nil
	})

	sb := New(Config{})
	if _, err := sb.Run(name, nil); err != nil {
		t.Fatalf("sandbox file isolation failed: %v", err)
	}
}

func TestNetworkNamespaceIsolated(t *testing.T) {
	ensureLinuxSupported(t)

	name := "netcheck"
	Register(name, func(data []byte) ([]byte, error) {
		// Should fail quickly because no network namespace routes exist.
		d := net.Dialer{Timeout: 300 * time.Millisecond}
		conn, err := d.Dial("tcp", "1.1.1.1:80")
		if err == nil {
			conn.Close()
			return nil, errors.New("network connection unexpectedly succeeded")
		}
		return []byte("ok"), nil
	})

	sb := New(Config{})
	if _, err := sb.Run(name, nil); err != nil {
		t.Fatalf("sandbox network isolation failed: %v", err)
	}
}

func TestMemoryLimitEnforced(t *testing.T) {
	ensureLinuxSupported(t)

	name := "memlimit"
	Register(name, func(data []byte) ([]byte, error) {
		// Attempt to allocate far above the imposed 128 MiB limit.
		_ = make([]byte, 300<<20)
		return []byte("ok"), nil
	})

	sb := New(Config{MemoryLimitBytes: 128 << 20})
	if _, err := sb.Run(name, nil); err == nil {
		t.Fatalf("expected memory limit to terminate worker, but run succeeded")
	}
}

func TestDevNullAvailable(t *testing.T) {
	ensureLinuxSupported(t)

	name := "devnull"
	Register(name, func(data []byte) ([]byte, error) {
		f, err := os.OpenFile("/dev/null", os.O_WRONLY, 0)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if _, err := f.Write([]byte("discard")); err != nil {
			return nil, err
		}
		return []byte("ok"), nil
	})

	sb := New(Config{})
	if _, err := sb.Run(name, nil); err != nil {
		t.Fatalf("sandbox /dev/null check failed: %v", err)
	}
}

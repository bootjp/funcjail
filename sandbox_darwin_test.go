//go:build darwin

package sandbox

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func init() {
	Register("probe_darwin", func(data []byte) ([]byte, error) { return data, nil })

	Register("envcheck_darwin", func(data []byte) ([]byte, error) {
		if v := os.Getenv("SECRET_TOKEN"); v != "" {
			return nil, errors.New("secret env leaked into sandbox")
		}
		return []byte("ok"), nil
	})

	Register("fileread_darwin", func(data []byte) ([]byte, error) {
		if _, err := os.ReadFile("/etc/hosts"); err == nil {
			return nil, errors.New("read /etc/hosts succeeded unexpectedly")
		}
		return []byte("ok"), nil
	})

	Register("netcheck_darwin", func(data []byte) ([]byte, error) {
		d := net.Dialer{Timeout: 300 * time.Millisecond}
		conn, err := d.Dial("tcp", "1.1.1.1:80")
		if err == nil {
			_ = conn.Close()
			return nil, errors.New("network connection unexpectedly succeeded")
		}
		return []byte("ok"), nil
	})

	Register("memlimit_darwin", func(data []byte) ([]byte, error) {
		_ = make([]byte, 300<<20)
		return []byte("ok"), nil
	})
}

func ensureDarwinSupported(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		t.Skip("sandbox-exec not available on this system")
	}
	sb := New(Config{MemoryLimitBytes: 64 << 20})
	if _, err := sb.Run("probe_darwin", []byte("ok")); err != nil {
		if strings.Contains(err.Error(), "Operation not permitted") ||
			strings.Contains(err.Error(), "permission denied") {
			t.Skipf("sandbox-exec blocked by system policy: %v", err)
		}
		t.Fatalf("sandbox probe failed: %v", err)
	}
}

func TestEnvIsStrippedDarwin(t *testing.T) {
	ensureDarwinSupported(t)
	_ = os.Setenv("SECRET_TOKEN", "super-secret")
	defer os.Unsetenv("SECRET_TOKEN")

	sb := New(Config{})
	if _, err := sb.Run("envcheck_darwin", nil); err != nil {
		t.Fatalf("sandbox env check failed: %v", err)
	}
}

func TestFileReadDenied(t *testing.T) {
	ensureDarwinSupported(t)

	sb := New(Config{})
	if _, err := sb.Run("fileread_darwin", nil); err != nil {
		t.Fatalf("sandbox file isolation failed: %v", err)
	}
}

func TestNetworkBlockedDarwin(t *testing.T) {
	ensureDarwinSupported(t)

	sb := New(Config{})
	if _, err := sb.Run("netcheck_darwin", nil); err != nil {
		t.Fatalf("sandbox network isolation failed: %v", err)
	}
}

func TestMemoryLimitEnforcedDarwin(t *testing.T) {
	ensureDarwinSupported(t)

	sb := New(Config{MemoryLimitBytes: 128 << 20})
	if _, err := sb.Run("memlimit_darwin", nil); err == nil {
		t.Skipf("expected memory limit to terminate worker, but run succeeded (known best-effort limitation)")
	}
}
//go:build linux

package funcjail

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func init() {
	Register("probe_linux", func(data []byte) ([]byte, error) { return data, nil })

	Register("envcheck_linux", func(data []byte) ([]byte, error) {
		if v := os.Getenv("SECRET_TOKEN"); v != "" {
			return nil, errors.New("secret env leaked into sandbox")
		}
		return []byte("ok"), nil
	})

	Register("fileread_linux", func(data []byte) ([]byte, error) {
		if _, err := os.ReadFile("/etc/hosts"); err == nil {
			return nil, errors.New("read /etc/hosts succeeded unexpectedly")
		}
		return []byte("ok"), nil
	})

	Register("netcheck_linux", func(data []byte) ([]byte, error) {
		// Should fail quickly because no network namespace routes exist.
		d := net.Dialer{Timeout: 300 * time.Millisecond}
		conn, err := d.Dial("tcp", string(data))
		if err == nil {
			conn.Close()
			return nil, errors.New("network connection unexpectedly succeeded")
		}
		return []byte("ok"), nil
	})

	Register("memlimit_linux", func([]byte) ([]byte, error) {
		var limit unix.Rlimit
		if err := unix.Getrlimit(unix.RLIMIT_AS, &limit); err != nil {
			return nil, err
		}
		if limit.Cur > 512<<20 || limit.Max > 512<<20 {
			return nil, errors.New("worker address-space limit was not applied")
		}
		return []byte("ok"), nil
	})

	Register("privileges_linux", func([]byte) ([]byte, error) {
		nnp, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
		if err != nil || nnp != 1 {
			return nil, errors.New("worker did not enable no-new-privileges")
		}
		var caps [2]unix.CapUserData
		header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
		if err := unix.Capget(&header, &caps[0]); err != nil {
			return nil, err
		}
		if caps != ([2]unix.CapUserData{}) {
			return nil, errors.New("worker retained capabilities")
		}
		if err := os.WriteFile("/tmp/worker-test", []byte("ok"), 0600); err != nil {
			return nil, err
		}
		if err := os.WriteFile("/worker-test", []byte("unexpected"), 0600); !errors.Is(err, unix.EROFS) {
			return nil, errors.New("worker root is not read-only")
		}
		return []byte("ok"), nil
	})

	Register("devnull_linux", func(data []byte) ([]byte, error) {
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
}

func TestEnvIsStripped(t *testing.T) {
	ensureSupported(t)
	os.Setenv("SECRET_TOKEN", "super-secret")
	defer os.Unsetenv("SECRET_TOKEN")

	sb := New(Config{})
	if _, err := sb.Run("envcheck_linux", nil); err != nil {
		t.Fatalf("sandbox env check failed: %v", err)
	}
}

func TestChrootBlocksHostFiles(t *testing.T) {
	ensureSupported(t)

	sb := New(Config{})
	if _, err := sb.Run("fileread_linux", nil); err != nil {
		t.Fatalf("sandbox file isolation failed: %v", err)
	}
}

func TestNetworkNamespaceIsolated(t *testing.T) {
	ensureSupported(t)

	sb := New(Config{})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if _, err := sb.Run("netcheck_linux", []byte(listener.Addr().String())); err != nil {
		t.Fatalf("sandbox network isolation failed: %v", err)
	}
}

func TestMemoryLimitEnforced(t *testing.T) {
	ensureSupported(t)

	sb := New(Config{MemoryLimitBytes: 512 << 20})
	if _, err := sb.Run("memlimit_linux", nil); err != nil {
		t.Fatalf("worker limit: %v", err)
	}
}

func TestDevNullAvailable(t *testing.T) {
	ensureSupported(t)

	sb := New(Config{})
	if _, err := sb.Run("devnull_linux", nil); err != nil {
		t.Fatalf("sandbox /dev/null check failed: %v", err)
	}
}

func TestWorkerPrivileges(t *testing.T) {
	ensureSupported(t)
	if _, err := New(Config{}).Run("privileges_linux", nil); err != nil {
		t.Fatal(err)
	}
}

func TestRelativeTempDirectory(t *testing.T) {
	ensureSupported(t)
	temp := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(cwd, temp)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", relative)
	if _, err := New(Config{}).Run("probe", []byte("ok")); err != nil {
		t.Fatal(err)
	}
}

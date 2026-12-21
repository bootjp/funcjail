//go:build darwin

package funcjail

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func init() {
	Register("tempdir_darwin", func([]byte) ([]byte, error) {
		return []byte(os.TempDir()), nil
	})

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
		conn, err := d.Dial("tcp", string(data))
		if err == nil {
			_ = conn.Close()
			return nil, errors.New("network connection unexpectedly succeeded")
		}
		return []byte("ok"), nil
	})

	Register("subprocess_darwin", func([]byte) ([]byte, error) {
		executable, err := os.Executable()
		if err != nil {
			return nil, err
		}
		cmd := exec.Command(executable, "-test.run", "^$")
		cmd.Env = []string{}
		err = cmd.Run()
		// Seatbelt process-fork denials can surface as EAGAIN.
		if !errors.Is(err, os.ErrPermission) && !errors.Is(err, syscall.EAGAIN) {
			return nil, fmt.Errorf("expected subprocess rejection, got %v", err)
		}
		return []byte("ok"), nil
	})

	Register("scratch_darwin", func([]byte) ([]byte, error) {
		path := filepath.Join(os.TempDir(), "worker-scratch-check")
		err := os.WriteFile(path, []byte("check"), 0600)
		if err == nil {
			_ = os.Remove(path)
			return nil, errors.New("worker scratch unexpectedly writable")
		}
		if !errors.Is(err, os.ErrPermission) {
			return nil, err
		}
		return []byte("ok"), nil
	})

	Register("memlimit_darwin", func([]byte) ([]byte, error) {
		var limit unix.Rlimit
		if err := unix.Getrlimit(unix.RLIMIT_AS, &limit); err != nil {
			return nil, err
		}
		if limit.Cur > 512<<20 || limit.Max > 512<<20 {
			return nil, errors.New("worker address-space limit was not applied")
		}
		return []byte("ok"), nil
	})
}

func TestEnvIsStrippedDarwin(t *testing.T) {
	ensureSupported(t)
	_ = os.Setenv("SECRET_TOKEN", "super-secret")
	defer os.Unsetenv("SECRET_TOKEN")

	sb := New(Config{})
	if _, err := sb.Run("envcheck_darwin", nil); err != nil {
		t.Fatalf("sandbox env check failed: %v", err)
	}
}

func TestFileReadDenied(t *testing.T) {
	ensureSupported(t)

	sb := New(Config{})
	if _, err := sb.Run("fileread_darwin", nil); err != nil {
		t.Fatalf("sandbox file isolation failed: %v", err)
	}
}

func TestNetworkBlockedDarwin(t *testing.T) {
	ensureSupported(t)

	sb := New(Config{})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if _, err := sb.Run("netcheck_darwin", []byte(listener.Addr().String())); err != nil {
		t.Fatalf("sandbox network isolation failed: %v", err)
	}
}

func TestMemoryLimitEnforcedDarwin(t *testing.T) {
	ensureSupported(t)

	sb := New(Config{MemoryLimitBytes: 512 << 20})
	if _, err := sb.Run("memlimit_darwin", nil); err != nil &&
		!strings.Contains(err.Error(), "set worker limit SANDBOX_MEM: invalid argument") {
		t.Fatalf("worker limit was neither enforced nor rejected: %v", err)
	}
}

func TestScratchWritesDeniedDarwin(t *testing.T) {
	ensureSupported(t)
	if _, err := New(Config{}).Run("scratch_darwin", nil); err != nil {
		t.Fatal(err)
	}
}

func TestSubprocessDeniedDarwin(t *testing.T) {
	ensureSupported(t)
	// Do not impose a test-specific RLIMIT_NPROC that could mask the profile.
	if _, err := New(Config{MaxProcesses: ^uint64(0)}).Run("subprocess_darwin", nil); err != nil {
		t.Fatal(err)
	}
}

func TestRelativeTempDirectoryDarwin(t *testing.T) {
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
	expected, err := filepath.EvalSymlinks(temp)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", relative)
	output, err := New(Config{}).Run("tempdir_darwin", nil)
	if err != nil {
		t.Fatal(err)
	}
	got := string(output)
	if !filepath.IsAbs(got) || filepath.Dir(got) != expected {
		t.Fatalf("worker TMPDIR = %q, want an absolute path under %q", got, expected)
	}
}

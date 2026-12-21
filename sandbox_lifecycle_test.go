//go:build linux || darwin

package funcjail

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("SANDBOX_WORKER") == "1" {
		New(Config{})
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func init() {
	Register("lifecycle-echo", func(input []byte) ([]byte, error) {
		return input, nil
	})
	Register("lifecycle-log", func(input []byte) ([]byte, error) {
		fmt.Fprintln(os.Stdout, "worker stdout diagnostic")
		return input, nil
	})
	Register("lifecycle-incomplete", func([]byte) ([]byte, error) {
		os.Exit(0)
		return nil, nil
	})

	Register("lifecycle-large-output", func([]byte) ([]byte, error) {
		return make([]byte, 1024), nil
	})
	Register("lifecycle-permission-error", func([]byte) ([]byte, error) {
		return nil, os.ErrPermission
	})
	Register("lifecycle-sleep", func([]byte) ([]byte, error) {
		time.Sleep(10 * time.Second)
		return nil, nil
	})
}

func ensureSupported(t testing.TB) {
	t.Helper()
	if _, err := New(Config{}).Run("probe", []byte("ok")); err != nil {
		if os.Getenv("SANDBOX_REQUIRE_SUPPORTED") != "1" && workerUnavailable(err) {
			t.Skipf("sandbox unavailable: %v", err)
		}
		t.Fatalf("sandbox probe: %v", err)
	}
}

func workerUnavailable(err error) bool {
	var startError *os.PathError
	if errors.As(err, &startError) && startError.Op == "fork/exec" {
		return startError.Path == "/usr/bin/sandbox-exec" && errors.Is(startError, os.ErrNotExist)
	}
	var exitError *exec.ExitError
	return errors.As(err, &exitError) && exitError.ExitCode() == workerEnvironmentStatus
}

func TestWorkerUnavailableDistinguishesStartupErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
		err  error
		want bool
	}{
		{"worker permission error", "/tmp/worker", os.ErrPermission, false},
		{"launcher permission error", "/usr/bin/sandbox-exec", os.ErrPermission, false},
		{"missing worker binary", "/tmp/worker", os.ErrNotExist, false},
		{"missing Seatbelt launcher", "/usr/bin/sandbox-exec", os.ErrNotExist, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := fmt.Errorf("start sandbox worker: %w", &os.PathError{Op: "fork/exec", Path: tc.path, Err: tc.err})
			if got := workerUnavailable(err); got != tc.want {
				t.Fatalf("workerUnavailable(%v) = %t, want %t", err, got, tc.want)
			}
		})
	}
}

func TestLifecycle(t *testing.T) {
	ensureSupported(t)
	t.Run("cancellation", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := New(Config{}).RunContext(ctx, "lifecycle-sleep", nil)
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second {
			t.Fatalf("sandbox cancellation after %s: %v", time.Since(start), err)
		}
	})
	t.Run("configured deadline", func(t *testing.T) {
		_, err := New(Config{Timeout: 100 * time.Millisecond}).Run("lifecycle-sleep", nil)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("sandbox deadline: %v", err)
		}
	})
	t.Run("oversized worker result", func(t *testing.T) {
		out, err := New(Config{MaxOutputBytes: 16}).Run("lifecycle-large-output", nil)
		if !errors.Is(err, ErrOutputLimit) || out != nil {
			t.Fatalf("large output: %q, %v", out, err)
		}
	})
	t.Run("separate result from logging", func(t *testing.T) {
		want := []byte("result")
		out, err := New(Config{}).Run("lifecycle-log", want)
		if err != nil || !bytes.Equal(out, want) {
			t.Fatalf("worker output: %q, %v", out, err)
		}
	})
	t.Run("no result", func(t *testing.T) {
		out, err := New(Config{}).Run("lifecycle-incomplete", nil)
		if err == nil || out != nil {
			t.Fatalf("incomplete worker result: %q, %v", out, err)
		}
	})

	t.Run("at limit", func(t *testing.T) {
		want := []byte("ok")
		out, err := New(Config{MaxInputBytes: 2, MaxOutputBytes: 2}).Run("lifecycle-echo", want)
		if err != nil || !bytes.Equal(out, want) {
			t.Fatalf("exact limit: %q, %v", out, err)
		}
	})
}

func TestCallbackErrorsAreNotSkipped(t *testing.T) {
	ensureSupported(t)
	_, err := New(Config{}).Run("lifecycle-permission-error", nil)
	if err == nil || workerUnavailable(err) {
		t.Fatalf("callback error classified as a setup failure: %v", err)
	}
}

func TestInputPreflight(t *testing.T) {
	if _, err := New(Config{MaxInputBytes: 1}).Run("lifecycle-echo", []byte("too much")); !errors.Is(err, ErrInputLimit) {
		t.Fatalf("oversized input: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(Config{}).RunContext(ctx, "lifecycle-echo", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context: %v", err)
	}
}

func TestLimitedOutput(t *testing.T) {
	overflows := 0
	w := &limitedOutput{remaining: 4, overflow: func() { overflows++ }}
	if n, err := w.Write([]byte("123456")); n != 6 || err != nil {
		t.Fatalf("write: %d, %v", n, err)
	}
	if got := w.buffer.String(); got != "1234" || overflows != 1 {
		t.Fatalf("buffered %q; overflow called %d times", got, overflows)
	}
}

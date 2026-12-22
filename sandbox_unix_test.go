//go:build linux || darwin

package funcjail

import (
	"os"
	"path/filepath"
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

func TestWorkerTempDirResolvesSymlinkBeforeParent(t *testing.T) {
	t.Setenv("TMPDIR", "") // Create fixtures independently of the caller's TMPDIR.
	root := t.TempDir()
	target := filepath.Join(root, "external", "child")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", link+string(os.PathSeparator)+"..")
	got, err := makeWorkerTempDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(got) })
	want, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(got) != want {
		t.Fatalf("worker temporary directory = %q, want it under %q", got, want)
	}
}

func TestRelativeWorkerTempDirUsesPhysicalWorkingDirectory(t *testing.T) {
	t.Setenv("TMPDIR", "") // Create fixtures independently of the caller's TMPDIR.
	root := t.TempDir()
	dir := filepath.Join(root, "real", "cwd")
	scratch := filepath.Join(root, "real", "scratch")
	for _, path := range []string{dir, scratch} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(alias); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(old); err != nil {
			t.Error(err)
		}
	})
	t.Setenv("PWD", alias)
	t.Setenv("TMPDIR", "../scratch")

	got, err := makeWorkerTempDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(got) })
	want, err := filepath.EvalSymlinks(scratch)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(got) != want {
		t.Fatalf("worker temporary directory = %q, want it under %q", got, want)
	}
}

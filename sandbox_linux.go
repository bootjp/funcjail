//go:build linux

package funcjail

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

func (s *Sandbox) workerCommand(ctx context.Context) (*exec.Cmd, func(), error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	tempDir, err := filepath.Abs(os.TempDir())
	if err != nil {
		return nil, nil, fmt.Errorf("resolve worker temporary directory: %w", err)
	}
	jail, err := os.MkdirTemp(tempDir, "go-sandbox-")
	if err != nil {
		return nil, nil, err
	}

	// The parent never mounts anything. All mounts belong to this worker.
	cmd := exec.CommandContext(ctx, executable)
	cmd.Env = []string{"SANDBOX_JAIL=" + jail}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS | syscall.CLONE_NEWPID |
			syscall.CLONE_NEWNET | syscall.CLONE_NEWIPC | syscall.CLONE_NEWUTS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
		Pdeathsig:   syscall.SIGKILL,
	}
	// Pdeathsig follows the thread that starts the worker.
	runtime.LockOSThread()
	return cmd, func() {
		runtime.UnlockOSThread()
		_ = os.Remove(jail)
	}, nil
}

func prepareWorker() error {
	runtime.GOMAXPROCS(1)
	if err := setupJail(os.Getenv("SANDBOX_JAIL")); err != nil {
		return fmt.Errorf("set up worker filesystem: %w", err)
	}
	if err := applyWorkerLimits(); err != nil {
		return err
	}
	if err := dropWorkerPrivileges(); err != nil {
		return fmt.Errorf("drop worker privileges: %w", err)
	}
	return nil
}

func setupJail(root string) error {
	if root == "" || !filepath.IsAbs(root) {
		return fmt.Errorf("invalid jail path")
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		if errors.Is(err, os.ErrPermission) {
			return fmt.Errorf("make worker mounts private: %w: %w", errWorkerEnvironment, err)
		}
		return fmt.Errorf("make worker mounts private: %w", err)
	}
	const restrictedMount = unix.MS_NOSUID | unix.MS_NODEV | unix.MS_NOEXEC
	if err := unix.Mount("tmpfs", root, "tmpfs", restrictedMount, "size=1m,mode=0755"); err != nil {
		return fmt.Errorf("mount worker root: %w", err)
	}
	for _, dirname := range []string{"dev", "tmp"} {
		if err := os.Mkdir(filepath.Join(root, dirname), 0755); err != nil {
			return err
		}
	}
	for _, name := range []string{"null", "zero", "urandom"} {
		target := filepath.Join(root, "dev", name)
		if err := os.WriteFile(target, nil, 0600); err != nil {
			return err
		}
		if err := unix.Mount(filepath.Join("/dev", name), target, "", unix.MS_BIND, ""); err != nil {
			return fmt.Errorf("bind worker device %s: %w", name, err)
		}
	}
	if err := unix.Mount("tmpfs", filepath.Join(root, "tmp"), "tmpfs", restrictedMount, "size=32m,mode=0700"); err != nil {
		return fmt.Errorf("mount worker scratch: %w", err)
	}
	if err := unix.Mount("", root, "", unix.MS_REMOUNT|unix.MS_RDONLY|restrictedMount, ""); err != nil {
		return fmt.Errorf("make worker root read-only: %w", err)
	}
	if err := unix.Chroot(root); err != nil {
		return err
	}
	return unix.Chdir("/")
}

func dropWorkerPrivileges() error {
	// Apply thread-local controls to every Go thread before calling application code.
	if err := allThreadsPrctl(unix.PR_SET_NO_NEW_PRIVS, 1); err != nil {
		return err
	}
	for capability := uintptr(0); ; capability++ {
		if _, err := unix.PrctlRetInt(unix.PR_CAPBSET_READ, capability, 0, 0, 0); err == unix.EINVAL {
			break
		} else if err != nil {
			return err
		}
		if err := allThreadsPrctl(unix.PR_CAPBSET_DROP, capability); err != nil {
			return err
		}
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var empty [2]unix.CapUserData
	_, _, errno := syscall.AllThreadsSyscall(syscall.SYS_CAPSET, uintptr(unsafe.Pointer(&header)), uintptr(unsafe.Pointer(&empty)), 0)
	runtime.KeepAlive(&header)
	runtime.KeepAlive(&empty)
	if errno != 0 {
		return errno
	}
	return nil
}

func allThreadsPrctl(option, value uintptr) error {
	_, _, errno := syscall.AllThreadsSyscall6(syscall.SYS_PRCTL, option, value, 0, 0, 0, 0)
	if errno != 0 {
		return fmt.Errorf("prctl %d: %w", option, errno)
	}
	return nil
}

package container

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
)

func Init(id string) error {
	stateDir := Path(id)

	pidPath := filepath.Join(stateDir, "container.pid")
	os.WriteFile(pidPath, []byte(strconv.Itoa(os.Getpid())), 0644)

	c, err := Load(id)
	if err != nil {
		return err
	}

	if err := syscall.Sethostname([]byte(c.ID)); err != nil {
		return fmt.Errorf("failed to set hostname: %w", err)
	}

	if err := ChangeRoot(c.rootfs()); err != nil {
		return fmt.Errorf("failed to change root: %w", err)
	}

	if err := os.MkdirAll("/proc", 0755); err != nil {
		return fmt.Errorf("failed to create /proc inside container: %w", err)
	}

	if err := syscall.Mount("proc", "/proc", "proc", 0, ""); err != nil {
		return fmt.Errorf("failed to mount procfs: %w", err)
	}

	hostResolv := "/etc/resolv.conf"
	if err := os.WriteFile(hostResolv, []byte("nameserver 1.1.1.1"), 0644); err != nil {
		return fmt.Errorf("failed to write container resolv.conf: %v", err)
	}

	path, err := exec.LookPath(c.Cmd[0])
	if err != nil {
		for _, dir := range []string{"/bin", "/usr/bin", "/sbin"} {
			absPath := filepath.Join(dir, c.Cmd[0])
			if _, statErr := os.Stat(absPath); statErr == nil {
				path = absPath
				err = nil
				break
			}
		}
	}
	return syscall.Exec(path, c.Cmd, append(c.Env, "HOSTNAME="+c.ID))
}

func ChangeRoot(newRoot string) error {
	if err := syscall.Chroot(newRoot); err != nil {
		return fmt.Errorf("chroot failed: %w", err)
	}
	if err := syscall.Chdir("/"); err != nil {
		return fmt.Errorf("chdir after chroot failed: %w", err)
	}
	return nil
}

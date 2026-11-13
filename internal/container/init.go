package container

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

func Init(id string) error {
	c, err := Load(id)
	if err != nil {
		return err
	}

	if err := syscall.Sethostname([]byte(c.ID)); err != nil {
		return fmt.Errorf("failed to set hostname: %w", err)
	}

	if err := changeRoot(c.rootfs()); err != nil {
		return fmt.Errorf("failed to change root: %w", err)
	}

	if err := os.MkdirAll("/proc", 0755); err != nil {
		return fmt.Errorf("failed to create /proc inside container: %w", err)
	}

	if err := syscall.Mount("proc", "/proc", "proc", 0, ""); err != nil {
		return fmt.Errorf("failed to mount procfs: %w", err)
	}

	resolvConf := "/etc/resolv.conf"
	if err := os.WriteFile(resolvConf, []byte("nameserver 1.1.1.1"), 0644); err != nil {
		return fmt.Errorf("failed to write container resolv.conf: %w", err)
	}

	// Docker creates a WorkingDir the image doesn't have
	if err := os.MkdirAll(c.WorkingDir, 0755); err != nil {
		return fmt.Errorf("failed to create working directory: %w", err)
	}
	if err := os.Chdir(c.WorkingDir); err != nil {
		return fmt.Errorf("failed to enter working directory: %w", err)
	}

	if len(c.Cmd) == 0 {
		return errors.New("no command given and the image has no default command")
	}
	for _, kv := range c.Env {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			// LookPath searches orca's own PATH, which is still the host's
			if err := os.Setenv("PATH", p); err != nil {
				return err
			}
		}
	}
	path, err := exec.LookPath(c.Cmd[0])
	if err != nil {
		return fmt.Errorf("command %q not found in the container", c.Cmd[0])
	}
	return syscall.Exec(path, c.Cmd, append(c.Env, "HOSTNAME="+c.ID))
}

func changeRoot(newRoot string) error {
	if err := syscall.Chroot(newRoot); err != nil {
		return fmt.Errorf("chroot failed: %w", err)
	}
	if err := syscall.Chdir("/"); err != nil {
		return fmt.Errorf("chdir after chroot failed: %w", err)
	}
	return nil
}

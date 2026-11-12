package container

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/ahmed0427/orca/internal/image"
)

func Init(id string) error {
	stateDir := image.ContainerPath(id)

	pidPath := filepath.Join(stateDir, "container.pid")
	os.WriteFile(pidPath, []byte(strconv.Itoa(os.Getpid())), 0644)

	configBytes, err := os.ReadFile(filepath.Join(stateDir, "config.json"))
	if err != nil {
		return fmt.Errorf("failed to read config: %w", err)
	}
	var cc ContainerConfig
	if err := json.Unmarshal(configBytes, &cc); err != nil {
		return fmt.Errorf("failed to unmarshal config bytes: %w", err)
	}

	if err := syscall.Sethostname([]byte(cc.Hostname)); err != nil {
		return fmt.Errorf("failed to set hostname: %w", err)
	}

	if err := ChangeRoot(cc.RootDir); err != nil {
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

	path, err := exec.LookPath(cc.Cmd[0])
	if err != nil {
		for _, dir := range []string{"/bin", "/usr/bin", "/sbin"} {
			absPath := filepath.Join(dir, cc.Cmd[0])
			if _, statErr := os.Stat(absPath); statErr == nil {
				path = absPath
				err = nil
				break
			}
		}
	}
	return syscall.Exec(path, cc.Cmd, append(cc.Env, "HOSTNAME="+cc.Hostname))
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

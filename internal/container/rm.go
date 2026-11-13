package container

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"syscall"
)

func RemoveContainer(id string) error {
	containerPath := Path(id)
	rootDir := filepath.Join(containerPath, "root")

	procTarget := filepath.Join(rootDir, "proc")
	if err := syscall.Unmount(procTarget, syscall.MNT_DETACH); err != nil {
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.EINVAL) {
			log.Printf("warning: failed to unmount procfs: %v", err)
		}
	}

	if err := syscall.Unmount(rootDir, syscall.MNT_DETACH); err != nil {
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.EINVAL) {
			log.Printf("warning: failed to unmount overlay root: %v", err)
		}
	}

	if err := cgroupFor(id).Destroy(); err != nil {
		log.Printf("warning: failed to remove cgroup dir: %v", err)
	}

	var ports string
	if c, err := Load(id); err == nil {
		ports = c.Ports
	}
	CleanupContainerNet(id, ports)

	if err := os.RemoveAll(containerPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove container directory: %w", err)
	}

	return nil
}

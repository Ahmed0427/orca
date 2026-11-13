package container

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func RemoveContainer(id string) error {
	containerPath := Path(id)
	rootDir := filepath.Join(containerPath, "root")
	cgroupPath := filepath.Join(CgroupRoot, "orca", id)
	parentCgroupProcs := filepath.Join(CgroupRoot, "orca", "cgroup.procs")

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

	var cgroupRemoveErr error
	for i := 0; i < 15; i++ {
		data, err := os.ReadFile(filepath.Join(cgroupPath, "cgroup.procs"))
		if err == nil {
			pids := strings.Fields(string(data))
			for _, pidStr := range pids {
				if pid, err := strconv.Atoi(pidStr); err == nil {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					_ = os.WriteFile(parentCgroupProcs, []byte(pidStr), 0644)
				}
			}
		}

		cgroupRemoveErr = os.Remove(cgroupPath)
		if cgroupRemoveErr == nil || os.IsNotExist(cgroupRemoveErr) {
			cgroupRemoveErr = nil
			break
		}

		time.Sleep(100 * time.Millisecond)
	}

	if cgroupRemoveErr != nil {
		log.Printf("warning: failed to remove cgroup dir: %v", cgroupRemoveErr)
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

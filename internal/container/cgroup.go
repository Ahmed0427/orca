package container

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

const CgroupRoot = "/sys/fs/cgroup"

type CgroupSpecs struct {
	MemoryMax, CPUMax, PidsMax string
}

func SetupCgroups(name string, limits CgroupSpecs, pid int) error {
	parent := filepath.Join(CgroupRoot, "orca")
	leaf := filepath.Join(parent, name)

	if err := os.MkdirAll(parent, 0755); err != nil {
		return fmt.Errorf("mkdir parent failed: %w", err)
	}

	_ = os.WriteFile(filepath.Join(parent, "cgroup.subtree_control"),
		[]byte("+cpu +memory +pids"), 0644)

	if err := os.MkdirAll(leaf, 0755); err != nil {
		return fmt.Errorf("mkdir leaf failed: %w", err)
	}

	write := func(file, val string) error {
		return os.WriteFile(filepath.Join(leaf, file), []byte(val), 0644)
	}

	if err := write("memory.max", IfEmpty(limits.MemoryMax, "max")); err != nil {
		return fmt.Errorf("failed to write memory.max: %w", err)
	}
	if err := write("pids.max", IfEmpty(limits.PidsMax, "max")); err != nil {
		return fmt.Errorf("failed to write pids.max: %w", err)
	}
	if limits.CPUMax != "" {
		if err := write("cpu.max", limits.CPUMax); err != nil {
			return fmt.Errorf("failed to write cpu.max: %w", err)
		}
	}

	return os.WriteFile(filepath.Join(leaf, "cgroup.procs"),
		[]byte(strconv.Itoa(pid)), 0644)
}

func IfEmpty(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

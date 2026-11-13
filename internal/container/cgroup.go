package container

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const cgroupRoot = "/sys/fs/cgroup/orca"

type Limits struct {
	Memory string // e.g. "256m"
	CPU    string // e.g. "1.5"
	Pids   string // max number of processes
}

type Cgroup struct {
	path string
}

func cgroupFor(id string) *Cgroup {
	return &Cgroup{path: filepath.Join(cgroupRoot, id)}
}

func newCgroup(id string, l Limits) (*Cgroup, error) {
	if err := os.MkdirAll(cgroupRoot, 0755); err != nil {
		return nil, fmt.Errorf("mkdir parent failed: %w", err)
	}
	// let child cgroups use these controllers
	_ = os.WriteFile(filepath.Join(cgroupRoot, "cgroup.subtree_control"),
		[]byte("+cpu +memory +pids"), 0644)

	g := cgroupFor(id)
	if err := os.MkdirAll(g.path, 0755); err != nil {
		return nil, fmt.Errorf("mkdir leaf failed: %w", err)
	}
	if err := g.setLimits(l); err != nil {
		return nil, err
	}
	return g, nil
}

func (g *Cgroup) setLimits(l Limits) error {
	write := func(file, val string) error {
		return os.WriteFile(filepath.Join(g.path, file), []byte(val), 0644)
	}
	if err := write("memory.max", ifEmpty(l.Memory, "max")); err != nil {
		return fmt.Errorf("failed to write memory.max: %w", err)
	}
	if err := write("pids.max", ifEmpty(l.Pids, "max")); err != nil {
		return fmt.Errorf("failed to write pids.max: %w", err)
	}
	if l.CPU != "" {
		val, err := cpuMax(l.CPU)
		if err != nil {
			return err
		}
		if err := write("cpu.max", val); err != nil {
			return fmt.Errorf("failed to write cpu.max: %w", err)
		}
	}
	return nil
}

func (g *Cgroup) addProcess(pid int) error {
	return os.WriteFile(filepath.Join(g.path, "cgroup.procs"), []byte(strconv.Itoa(pid)), 0644)
}

func (g *Cgroup) Destroy() error {
	parentProcs := filepath.Join(cgroupRoot, "cgroup.procs")
	var err error
	for i := 0; i < 15; i++ {
		data, readErr := os.ReadFile(filepath.Join(g.path, "cgroup.procs"))
		if readErr == nil {
			for _, pidStr := range strings.Fields(string(data)) {
				if pid, convErr := strconv.Atoi(pidStr); convErr == nil {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					_ = os.WriteFile(parentProcs, []byte(pidStr), 0644)
				}
			}
		}

		err = os.Remove(g.path)
		if err == nil || os.IsNotExist(err) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

func ifEmpty(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// cpuMax turns a CPU count like "1.5" into cpu.max's "<quota> <period>"
// format: the cgroup may run 150000µs out of every 100000µs.
func cpuMax(cpus string) (string, error) {
	const period = 100000
	n, err := strconv.ParseFloat(cpus, 64)
	quota := int(n * period)
	if err != nil || quota < 1000 {
		return "", fmt.Errorf("invalid CPU limit %q", cpus)
	}
	return fmt.Sprintf("%d %d", quota, period), nil
}

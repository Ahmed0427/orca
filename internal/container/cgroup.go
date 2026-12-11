package container

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const cgroupRoot = "/sys/fs/cgroup/orca"

type Limits struct {
	Memory string // e.g. "256m"
	CPU    string // e.g. "1.5"
	Pids   string // max number of processes
}

type cgroup struct {
	path string
}

func cgroupFor(id string) *cgroup {
	return &cgroup{path: filepath.Join(cgroupRoot, id)}
}

func newCgroup(id string, l Limits) (*cgroup, error) {
	if err := os.MkdirAll(cgroupRoot, 0755); err != nil {
		return nil, fmt.Errorf("mkdir parent failed: %w", err)
	}
	// let child cgroups use these controllers
	if err := os.WriteFile(filepath.Join(cgroupRoot, "cgroup.subtree_control"),
		[]byte("+cpu +memory +pids"), 0644); err != nil {
		return nil, fmt.Errorf("failed to enable cgroup controllers: %w", err)
	}

	g := cgroupFor(id)
	if err := os.MkdirAll(g.path, 0755); err != nil {
		return nil, fmt.Errorf("mkdir leaf failed: %w", err)
	}
	if err := g.setLimits(l); err != nil {
		return nil, err
	}
	return g, nil
}

func (g *cgroup) setLimits(l Limits) error {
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

// destroy kills every process in the cgroup and removes it.
func (g *cgroup) destroy() error {
	err := g.kill()
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.Remove(g.path)
}

// kill sends SIGKILL to every process in the cgroup and waits until
// they are all gone.
func (g *cgroup) kill() error {
	err := os.WriteFile(filepath.Join(g.path, "cgroup.kill"), []byte("1"), 0644)
	if err != nil {
		return err
	}
	return g.waitEmpty(2 * time.Second)
}

// populated reports whether the cgroup has live processes.
func (g *cgroup) populated() (bool, error) {
	events := filepath.Join(g.path, "cgroup.events")
	data, err := os.ReadFile(events)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil // cgroup is gone
	}
	if err != nil {
		return false, err
	}
	return strings.Contains(string(data), "populated 1"), nil
}

// waitEmpty returns once cgroup.events says "populated 0". inotify makes
// the kernel wake us when that file changes, so there's no polling.
func (g *cgroup) waitEmpty(timeout time.Duration) error {
	events := filepath.Join(g.path, "cgroup.events")
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if _, err := unix.InotifyAddWatch(fd, events, unix.IN_MODIFY); err != nil {
		return err
	}

	deadline := time.Now().Add(timeout)
	buf := make([]byte, 4096)
	for {
		data, err := os.ReadFile(events)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), "populated 0") {
			return nil
		}
		left := time.Until(deadline)
		if left <= 0 {
			return fmt.Errorf("processes still running in %s", g.path)
		}
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		if _, err := unix.Poll(fds, int(left.Milliseconds())); err != nil && err != unix.EINTR {
			return err
		}
		if fds[0].Revents&unix.POLLIN != 0 {
			_, _ = unix.Read(fd, buf) // drain the event; we re-read the file anyway
		}
	}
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

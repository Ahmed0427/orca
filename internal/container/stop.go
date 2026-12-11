package container

import (
	"errors"
	"syscall"
	"time"
)

// Stop asks the container to exit with SIGTERM and kills whatever is
// left after timeout. The first process is PID 1 in its namespace, and
// PID 1 ignores SIGTERM unless it handles it, so some containers only
// stop at the kill, like in Docker.
func Stop(id string, timeout time.Duration) error {
	c, err := Load(id)
	if err != nil {
		return err
	}
	g := cgroupFor(id)
	alive, err := g.populated()
	if err != nil {
		return err
	}
	if !alive || c.Pid == 0 {
		return nil // already stopped, or never started
	}

	// ESRCH: it exited between the check above and now
	err = syscall.Kill(c.Pid, syscall.SIGTERM)
	if err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	if g.waitEmpty(timeout) == nil {
		return nil
	}
	return g.kill()
}

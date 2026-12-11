package container

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"syscall"
)

// Exec runs userCmd inside a running container and returns its exit
// code. The error is only for failures to start it.
func Exec(id string, userCmd []string) (int, error) {
	c, err := Load(id)
	if err != nil {
		return 0, err
	}
	if c.Status() != "Up" {
		return 0, fmt.Errorf("container %s is not running", id)
	}

	cgroupDir, err := os.Open(cgroupFor(c.ID).path)
	if err != nil {
		return 0, err
	}
	defer cgroupDir.Close()

	args := []string{"-t", strconv.Itoa(c.Pid), "-m", "-u", "-i", "-n", "-p", "-r", "-w"}
	cmd := exec.Command("nsenter", append(args, userCmd...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// nsenter looks the command up with this PATH, not the host's
	cmd.Env = slices.Clone(c.Env)
	// start inside the container's cgroup, so its limits apply
	cmd.SysProcAttr = &syscall.SysProcAttr{
		UseCgroupFD: true,
		CgroupFD:    int(cgroupDir.Fd()),
	}

	err = cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return 0, err
	}
	return exitCode(err), nil
}

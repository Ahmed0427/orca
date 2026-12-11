package container

import (
	"cmp"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/ahmed0427/orca/internal/image"
	"golang.org/x/sys/unix"
)

type Options struct {
	Ports   string // "hostPort:containerPort"
	EnvVars []string
	Limits  Limits
}

// orca re-runs itself with these arguments to become the shim or a
// container's init process (see main).
const (
	SentinelShim = "_shim_"
	SentinelInit = "_init_"
)

func newIsolatedCmd(id string) (*exec.Cmd, error) {
	const cloneFlags = syscall.CLONE_NEWNS |
		syscall.CLONE_NEWUTS |
		syscall.CLONE_NEWPID |
		syscall.CLONE_NEWIPC

	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("failed to get executable path: %w", err)
	}

	netns := (&endpoint{ContainerID: id}).netns()
	cmd := exec.Command("ip", "netns", "exec", netns, exe, SentinelInit, id)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: cloneFlags,
	}

	return cmd, nil
}

func hasEnv(env []string, key string) bool {
	return slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, key+"=") })
}

// defaultPath is Docker's PATH for images that don't set one.
const defaultPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// Create prepares a container from img: its folder, filesystem, saved
// state and network. cmd overrides the image's default command.
func Create(img *image.Image, cmd []string, opts Options) (*Container, error) {
	id, err := createDir()
	if err != nil {
		return nil, err
	}

	var success bool
	defer func() {
		if !success {
			_ = Remove(id)
		}
	}()

	env := slices.Clone(img.Config.Config.Env)
	if !hasEnv(env, "PATH") {
		env = append(env, "PATH="+defaultPath)
	}
	env = append(env, "TERM="+os.Getenv("TERM"))
	for _, v := range opts.EnvVars {
		keyExists := false
		k, _, _ := strings.Cut(v, "=")
		for i := range env {
			if strings.HasPrefix(env[i], k+"=") {
				keyExists = true
				env[i] = v
			}
		}
		if !keyExists {
			env = append(env, v)
		}
	}

	c := &Container{
		ID:         id,
		Image:      img.Ref,
		Cmd:        argv(img.Config.Config.Entrypoint, img.Config.Config.Cmd, cmd),
		Env:        env,
		WorkingDir: cmp.Or(img.Config.Config.WorkingDir, "/"),
		User:       img.Config.Config.User,
		Ports:      opts.Ports,
		Limits:     opts.Limits,
		CreatedAt:  time.Now(),
	}
	if err := c.mountOverlay(img); err != nil {
		return nil, err
	}
	if err := c.save(); err != nil {
		return nil, err
	}

	endpoint, err := DefaultBridge.attach(c.ID, c.Ports)
	if err != nil {
		return nil, err
	}
	c.IP = endpoint.IP
	if err := c.save(); err != nil {
		return nil, err
	}
	success = true
	return c, nil
}

// argv follows Docker's rule: the user's command replaces the image's
// Cmd, and the image's Entrypoint, if any, runs in front of either.
func argv(entrypoint, imageCmd, userCmd []string) []string {
	cmd := imageCmd
	if len(userCmd) > 0 {
		cmd = userCmd
	}
	return append(slices.Clone(entrypoint), cmd...)
}

// Start runs the container. Attached, it returns when the container
// exits; detached, it returns once the container is running.
func (c *Container) Start(detach bool) error {
	if detach {
		return c.runDetached()
	}
	return c.runAttached()
}

// start launches the container's first process and saves its host PID.
func (c *Container) start(stdin io.Reader, stdout, stderr io.Writer) (*exec.Cmd, error) {
	g, err := newCgroup(c.ID, c.Limits)
	if err != nil {
		return nil, err
	}
	cgroupDir, err := os.Open(g.path)
	if err != nil {
		return nil, err
	}
	defer cgroupDir.Close()

	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer r.Close()

	cmd, err := newIsolatedCmd(c.ID)
	if err != nil {
		return nil, fmt.Errorf("new isolated cmd: %w", err)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	cmd.ExtraFiles = []*os.File{w}
	// the kernel creates the process inside the cgroup, so it never runs without limits
	cmd.SysProcAttr.UseCgroupFD = true
	cmd.SysProcAttr.CgroupFD = int(cgroupDir.Fd())

	err = cmd.Start()
	w.Close()
	if err != nil {
		return nil, fmt.Errorf("start container: %w", err)
	}

	c.Pid = cmd.Process.Pid
	if err := c.save(); err != nil {
		return nil, err
	}

	_, _ = io.Copy(io.Discard, r)
	return cmd, nil
}

func (c *Container) runAttached() error {
	exeCmd, err := c.start(os.Stdin, os.Stdout, os.Stderr)
	if err != nil {
		return err
	}

	sigChan := make(chan os.Signal, 32)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGHUP)
	defer signal.Stop(sigChan)
	go func() {
		for sig := range sigChan {
			_ = exeCmd.Process.Signal(sig) // fails only if it has just exited
		}
	}()

	return c.wait(exeCmd)
}

// wait blocks until the container's first process exits, then frees
// its network and records the exit code.
func (c *Container) wait(cmd *exec.Cmd) error {
	code := exitCode(cmd.Wait())
	c.endpoint().detach()
	c.ExitCode = &code
	return c.save()
}

// exitCode turns the error from waiting on a process into the code a
// shell would report: 128+signal if a signal killed it.
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return 1
	}
	if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return exitErr.ExitCode()
}

func (c *Container) runDetached() error {
	stateDir := c.dir()

	shimLog, err := os.OpenFile(filepath.Join(stateDir, "shim.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}

	shimCmd := exec.Command("/proc/self/exe", SentinelShim, c.ID)
	shimCmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}
	shimCmd.Stdout = shimLog
	shimCmd.Stderr = shimLog

	ready, readyW, err := os.Pipe()
	if err != nil {
		return err
	}
	defer ready.Close()
	shimCmd.ExtraFiles = []*os.File{readyW} // fd 3 in the shim

	if err := shimCmd.Start(); err != nil {
		return err
	}
	readyW.Close()

	// returns once the shim closes fd 3 (container started) or exits
	_, _ = io.Copy(io.Discard, ready)

	fmt.Println(c.ID)
	return nil
}

func RunShim(id string) error {
	ready := os.NewFile(3, "ready")
	defer ready.Close()
	unix.CloseOnExec(3) // must not leak into the container, or run -d waits for it to exit

	c, err := Load(id)
	if err != nil {
		return err
	}
	stateDir := c.dir()

	outLog, err := os.OpenFile(filepath.Join(stateDir, "output.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}
	defer outLog.Close()

	devNull, err := os.Open(os.DevNull)
	if err != nil {
		return err
	}
	defer devNull.Close()
	exeCmd, err := c.start(devNull, outLog, outLog)
	if err != nil {
		return err
	}
	ready.Close()

	return c.wait(exeCmd)
}

func createDir() (string, error) {
	id := genID()
	path := stateDir(id)
	if err := os.MkdirAll(path, 0755); err != nil {
		return "", err
	}
	return id, nil
}

func (c *Container) mountOverlay(img *image.Image) error {
	lowers, err := img.LayerDirs()
	if err != nil {
		return err
	}
	upper := filepath.Join(c.dir(), "upper")
	work := filepath.Join(c.dir(), "work")
	root := c.rootfs()
	for _, d := range []string{upper, work, root} {
		if err := os.MkdirAll(d, 0755); err != nil {
			return err
		}
	}
	opts := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s",
		strings.Join(lowers, ":"), upper, work)
	return unix.Mount("overlay", root, "overlay", 0, opts)
}

func genID() string {
	b := make([]byte, 6)
	binary.BigEndian.PutUint32(b[0:4], uint32(time.Now().Unix()))
	_, err := rand.Read(b[4:6])
	if err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

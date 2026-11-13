package container

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ahmed0427/orca/internal/image"
	"golang.org/x/sys/unix"
)

type RunOptions struct {
	Detach  bool
	PortMap string
	Limits  CgroupSpecs
}

var (
	SentinelShim = "_shim_"
	SentinelInit = "_init_"
)

func NewIsolatedCmd(id string) *exec.Cmd {
	const cloneFlags = syscall.CLONE_NEWNS |
		syscall.CLONE_NEWUTS |
		syscall.CLONE_NEWPID |
		syscall.CLONE_NEWIPC

	exe, err := os.Executable()
	if err != nil {
		log.Fatalf("failed to get executable path: %v", err)
	}

	cmd := exec.Command("ip", "netns", "exec", id[len(id)-8:], exe, SentinelInit, id)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: cloneFlags,
	}

	return cmd
}

func RunImage(img *image.Image, userCmd []string, opts RunOptions) error {
	id, err := CreateContainerDir()
	if err != nil {
		return err
	}

	var success bool
	defer func() {
		if !success {
			_ = RemoveContainer(id)
		}
	}()

	if err := MountOverlay(id, img); err != nil {
		return err
	}

	cmd := img.Config.Config.Cmd
	if len(userCmd) > 0 {
		cmd = userCmd
	}
	env := append(img.Config.Config.Env, "TERM="+os.Getenv("TERM"))

	c := &Container{
		ID:        id,
		Image:     img.Ref,
		Cmd:       cmd,
		Env:       env,
		Ports:     opts.PortMap,
		Limits:    opts.Limits,
		CreatedAt: time.Now(),
	}
	if err := c.save(); err != nil {
		return err
	}

	success = true
	CreateContainerNet(c)

	if opts.Detach {
		return StartDetached(c)
	}
	return StartAttached(c)
}

func StartAttached(c *Container) error {
	exeCmd := NewIsolatedCmd(c.ID)

	exeCmd.Stdout = os.Stdout
	exeCmd.Stderr = os.Stderr
	exeCmd.Stdin = os.Stdin

	if err := exeCmd.Start(); err != nil {
		return fmt.Errorf("start container: %w", err)
	}

	// Apply cgroups from host using the child's host PID
	if err := SetupCgroups(c.ID, c.Limits, exeCmd.Process.Pid); err != nil {
		log.Printf("warning: cgroup apply failed: %v", err)
	}

	sigChan := make(chan os.Signal, 32)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGHUP)
	defer signal.Stop(sigChan)
	go func() {
		for sig := range sigChan {
			exeCmd.Process.Signal(sig)
		}
	}()

	err := exeCmd.Wait()
	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = 1
		}
	}

	CleanupContainerNet(c.ID, c.Ports)
	return os.WriteFile(filepath.Join(c.dir(), "exit-code"),
		[]byte(strconv.Itoa(exitCode)), 0644)
}

func StartDetached(c *Container) error {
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

	if err := shimCmd.Start(); err != nil {
		return err
	}
	shimCmd.Process.Release()

	fmt.Println(c.ID)
	return nil
}

func RunShim(id string) error {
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

	devNull, _ := os.Open(os.DevNull)
	exeCmd := NewIsolatedCmd(id)
	exeCmd.Stdin = devNull
	exeCmd.Stdout = outLog
	exeCmd.Stderr = outLog

	if err := exeCmd.Start(); err != nil {
		return err
	}

	// Apply cgroups from host inside the shim process using the child's host PID
	if err := SetupCgroups(c.ID, c.Limits, exeCmd.Process.Pid); err != nil {
		log.Printf("warning: cgroup apply failed: %v", err)
	}

	err = exeCmd.Wait()
	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = 1
		}
	}

	CleanupContainerNet(c.ID, c.Ports)
	return os.WriteFile(filepath.Join(stateDir, "exit-code"),
		[]byte(strconv.Itoa(exitCode)), 0644)
}

func CreateContainerDir() (string, error) {
	id := GenHexID()
	path := Path(id)
	if err := os.MkdirAll(path, 0755); err != nil {
		return "", err
	}
	return id, nil
}

func MountOverlay(id string, img *image.Image) error {
	lowers, err := img.LayerDirs()
	if err != nil {
		return err
	}
	containerPath := Path(id)
	upper := filepath.Join(containerPath, "upper")
	work := filepath.Join(containerPath, "work")
	root := filepath.Join(containerPath, "root")
	for _, d := range []string{upper, work, root} {
		os.MkdirAll(d, 0755)
	}
	opts := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s",
		strings.Join(lowers, ":"), upper, work)
	return unix.Mount("overlay", root, "overlay", 0, opts)
}

func GenHexID() string {
	b := make([]byte, 6)
	binary.BigEndian.PutUint32(b[0:4], uint32(time.Now().Unix()))
	_, err := rand.Read(b[4:6])
	if err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

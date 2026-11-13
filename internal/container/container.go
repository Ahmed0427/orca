package container

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const stateRoot = "/var/orca/containers"

func stateDir(id string) string { return filepath.Join(stateRoot, id) }

type Container struct {
	ID        string
	Image     string
	Cmd       []string
	Env       []string
	Ports     string
	IP        string
	Limits    Limits
	CreatedAt time.Time
	Pid       int  // host PID of the container's first process
	ExitCode  *int // nil while running
}

func (c *Container) Status() string {
	if c.ExitCode != nil {
		return fmt.Sprintf("Exited (%d)", *c.ExitCode)
	}
	return "Up"
}

func (c *Container) dir() string    { return stateDir(c.ID) }
func (c *Container) rootfs() string { return filepath.Join(c.dir(), "root") }

func (c *Container) endpoint() *Endpoint {
	return &Endpoint{ContainerID: c.ID, IP: c.IP, Ports: c.Ports}
}

func (c *Container) save() error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(c.dir(), "state.json.tmp")
	if err := os.WriteFile(tmp, b, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(c.dir(), "state.json"))
}

func Load(id string) (*Container, error) {
	b, err := os.ReadFile(filepath.Join(stateDir(id), "state.json"))
	if err != nil {
		return nil, fmt.Errorf("container %s: %w", id, err)
	}
	var c Container
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("container %s: corrupted state: %w", id, err)
	}
	return &c, nil
}

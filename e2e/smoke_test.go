//go:build e2e

// Package e2e drives the real orca binary. It needs root and network.
// Run it with `make e2e`.
package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const testImage = "busybox:musl"

// realImage sets Entrypoint, WorkingDir and User, like most real images.
const realImage = "haproxy:3.2-alpine"

var orcaBin string

// TestMain runs once before all tests: check root, pull the images.
func TestMain(m *testing.M) {
	if os.Geteuid() != 0 {
		fmt.Println("e2e tests need root, skipping")
		os.Exit(0)
	}
	orcaBin = os.Getenv("ORCA_BIN")
	if orcaBin == "" {
		fmt.Println("ORCA_BIN not set (use `make e2e`)")
		os.Exit(1)
	}
	for _, img := range []string{testImage, realImage} {
		if out, err := exec.Command(orcaBin, "pull", img).CombinedOutput(); err != nil {
			fmt.Printf("pull %s failed: %v\n%s", img, err, out)
			os.Exit(1)
		}
	}
	os.Exit(m.Run())
}

// orca runs the binary with a timeout so a hung container can't hang the suite.
func orca(t *testing.T, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, orcaBin, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("orca %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// removeNewContainers deletes containers created after this call,
// leaving any containers the user already had alone.
func removeNewContainers(t *testing.T) {
	t.Helper()
	before := containerIDs(t)
	t.Cleanup(func() {
		for id := range containerIDs(t) {
			if !before[id] {
				orca(t, "rm", id)
			}
		}
	})
}

func containerIDs(t *testing.T) map[string]bool {
	t.Helper()
	entries, err := os.ReadDir("/var/orca/containers")
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, e := range entries {
		ids[e.Name()] = true
	}
	return ids
}

func TestPulledImageIsListedAndValid(t *testing.T) {
	if out := orca(t, "images"); !strings.Contains(out, "docker.io/library/"+testImage) {
		t.Errorf("image not listed:\n%s", out)
	}
	orca(t, "verify", testImage)
}

func TestRunEcho(t *testing.T) {
	removeNewContainers(t)
	out := orca(t, "run", testImage, "echo", "hello from orca")
	if !strings.Contains(out, "hello from orca") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestRunExitCode(t *testing.T) {
	removeNewContainers(t)
	err := exec.Command(orcaBin, "run", testImage, "sh", "-c", "exit 3").Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Errorf("orca run exited with %v, want exit status 3", err)
	}
}

// runDetached starts `orca run -d` and returns the container ID it prints.
func runDetached(t *testing.T, args ...string) string {
	t.Helper()
	out := strings.Fields(orca(t, append([]string{"run", "-d", testImage}, args...)...))
	return out[len(out)-1]
}

func TestPidIsHostPid(t *testing.T) {
	removeNewContainers(t)
	id := runDetached(t, "sleep", "1000")

	var state struct{ Pid int }
	b, err := os.ReadFile("/var/orca/containers/" + id + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &state); err != nil {
		t.Fatal(err)
	}
	if state.Pid <= 1 {
		t.Fatalf("saved Pid = %d, want the container's PID on the host", state.Pid)
	}
	cgroup, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", state.Pid))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cgroup), "/orca/"+id) {
		t.Errorf("PID %d is not in the container's cgroup: %s", state.Pid, cgroup)
	}
}

func TestRmIsFast(t *testing.T) {
	removeNewContainers(t)
	id := runDetached(t, "sleep", "1000")

	start := time.Now()
	orca(t, "rm", id)
	if d := time.Since(start); d > time.Second {
		t.Errorf("rm took %v, want under 1s", d)
	}
}

func TestRmKillsAllProcesses(t *testing.T) {
	removeNewContainers(t)
	id := runDetached(t, "sh", "-c", "sleep 1000 & sleep 1000")
	cgroup := "/sys/fs/cgroup/orca/" + id

	var pids []string
	for range 50 { // sh may not have forked yet
		b, err := os.ReadFile(cgroup + "/cgroup.procs")
		if err != nil {
			t.Fatal(err)
		}
		if pids = strings.Fields(string(b)); len(pids) >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(pids) < 2 {
		t.Fatalf("want at least 2 processes in the container, got %v", pids)
	}

	orca(t, "rm", id)
	for _, pid := range pids {
		if _, err := os.Stat("/proc/" + pid); err == nil {
			t.Errorf("process %s still alive after rm", pid)
		}
	}
	if _, err := os.Stat(cgroup); err == nil {
		t.Errorf("cgroup %s still exists after rm", cgroup)
	}
}

func TestRunMissingCommandFailsClearly(t *testing.T) {
	removeNewContainers(t)
	out, err := exec.Command(orcaBin, "run", testImage, "no-such-command").CombinedOutput()
	if err == nil {
		t.Fatal("run succeeded, want failure")
	}
	if !strings.Contains(string(out), `command "no-such-command" not found`) {
		t.Errorf("unclear error:\n%s", out)
	}
}

// haproxy's entrypoint puts "haproxy" in front of arguments starting with "-".
func TestRunUsesEntrypoint(t *testing.T) {
	removeNewContainers(t)
	if out := orca(t, "run", realImage, "-v"); !strings.Contains(out, "HAProxy version") {
		t.Errorf("entrypoint didn't run:\n%s", out)
	}
}

func TestRunStartsInWorkingDir(t *testing.T) {
	removeNewContainers(t)
	if out := orca(t, "run", realImage, "pwd"); strings.TrimSpace(out) != "/var/lib/haproxy" {
		t.Errorf("pwd = %q, want /var/lib/haproxy", out)
	}
}

func TestRunKeepsFileOwners(t *testing.T) {
	removeNewContainers(t)
	if out := orca(t, "run", realImage, "stat", "-c", "%U", "/var/lib/haproxy"); strings.TrimSpace(out) != "haproxy" {
		t.Errorf("/var/lib/haproxy owner = %q, want haproxy", out)
	}
}

func TestRunHasDevNull(t *testing.T) {
	removeNewContainers(t)
	orca(t, "run", testImage, "sh", "-c", "test -c /dev/null && echo hi > /dev/null")
}

func TestRunHasDevptsAndShm(t *testing.T) {
	removeNewContainers(t)
	orca(t, "run", testImage, "sh", "-c", "grep -q ' /dev/pts devpts ' /proc/mounts && touch /dev/shm/x")
}

func TestRunAsImageUser(t *testing.T) {
	removeNewContainers(t)
	if out := orca(t, "run", realImage, "id", "-un"); strings.TrimSpace(out) != "haproxy" {
		t.Errorf("user = %q, want haproxy", out)
	}
}

func TestRunSetsHome(t *testing.T) {
	removeNewContainers(t)
	if out := orca(t, "run", realImage, "sh", "-c", "echo $HOME"); strings.TrimSpace(out) != "/var/lib/haproxy" {
		t.Errorf("HOME = %q, want /var/lib/haproxy", out)
	}
}

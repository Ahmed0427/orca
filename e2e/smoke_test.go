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

// statePid returns the host PID that orca saved for container id.
func statePid(t *testing.T, id string) int {
	t.Helper()
	var state struct{ Pid int }
	b, err := os.ReadFile("/var/orca/containers/" + id + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &state); err != nil {
		t.Fatal(err)
	}
	return state.Pid
}

func TestPidIsHostPid(t *testing.T) {
	removeNewContainers(t)
	id := runDetached(t, "sleep", "1000")
	pid := statePid(t, id)
	if pid <= 1 {
		t.Fatalf("saved Pid = %d, want the container's PID on the host", pid)
	}
	cgroup, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cgroup), "/orca/"+id) {
		t.Errorf("PID %d is not in the container's cgroup: %s", pid, cgroup)
	}
}

// nsenter -m lands in the root of the container's mount namespace. After
// chroot that was still the host's /; after pivot_root it's the image's.
func TestHostRootIsGone(t *testing.T) {
	removeNewContainers(t)
	pid := statePid(t, runDetached(t, "sleep", "1000"))
	// ls exits 1 when the path is missing, so only the output matters
	out, _ := exec.Command("nsenter", "-t", fmt.Sprint(pid), "-m", "/bin/ls", "-d", "/var/orca").CombinedOutput()
	if !strings.Contains(string(out), "ls: /var/orca: No such file") {
		t.Errorf("host's /var/orca is reachable from the container's mount namespace:\n%s", out)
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

// TestRunOutput runs one command per case and checks how its output starts.
func TestRunOutput(t *testing.T) {
	tests := []struct {
		name  string
		image string
		args  []string
		want  string
	}{
		{"echo", testImage, []string{"echo", "hello from orca"}, "hello from orca"},
		// haproxy's entrypoint puts "haproxy" in front of arguments starting with "-"
		{"entrypoint", realImage, []string{"-v"}, "HAProxy version"},
		{"working dir", realImage, []string{"pwd"}, "/var/lib/haproxy\n"},
		{"file owners kept", realImage, []string{"stat", "-c", "%U", "/var/lib/haproxy"}, "haproxy\n"},
		{"image user", realImage, []string{"id", "-un"}, "haproxy\n"},
		{"HOME", realImage, []string{"sh", "-c", "echo $HOME"}, "/var/lib/haproxy\n"},
		{"/dev/null", testImage, []string{"sh", "-c", "test -c /dev/null && echo ok > /dev/null && echo ok"}, "ok\n"},
		{"devpts and shm", testImage, []string{"sh", "-c", "grep -q ' /dev/pts devpts ' /proc/mounts && touch /dev/shm/x && echo ok"}, "ok\n"},
		// no "shared:" or "master:" tag means no mount is linked to the host's
		{"mounts private", testImage, []string{"sh", "-c", "grep -cE 'shared:|master:' /proc/self/mountinfo; true"}, "0\n"},
		// Docker's 14 default capabilities as a bit mask
		{"capabilities", testImage, []string{"grep", "Cap", "/proc/self/status"}, "00000000a80425fb"},
		{"no_new_privs", testImage, []string{"grep", "NoNewPrivs", "/proc/self/status"}, "NoNewPrivs:\t1\n"},
	}
	removeNewContainers(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := orca(t, append([]string{"run", tt.image}, tt.args...)...)
			if !strings.Contains(out, tt.want) {
				t.Errorf("orca run %s %q:\n%s\nwant output starting with %q", tt.image, tt.args, out, tt.want)
			}
		})
	}
}

// TestRunEnv checks that -e adds new variables and overrides ones the
// container would get anyway, without leaving a second copy behind.
func TestRunEnv(t *testing.T) {
	removeNewContainers(t)
	out := orca(t, "run", "-e", "PATH=/bin", "-e", "FOO=bar", testImage,
		"sh", "-c", "env | grep -c ^PATH=; printenv PATH; printenv FOO")
	if want := "1\n/bin\nbar\n"; !strings.HasPrefix(out, want) {
		t.Errorf("got:\n%s\nwant output starting with %q", out, want)
	}
}

// TestRunEnvHostname checks that HOSTNAME appears exactly once
func TestRunEnvHostname(t *testing.T) {
	removeNewContainers(t)
	out := orca(t, "run", "-e", "HOSTNAME=custom", testImage,
		"sh", "-c", "env | grep -c ^HOSTNAME=; printenv HOSTNAME")
	if want := "1\ncustom\n"; !strings.HasPrefix(out, want) {
		t.Errorf("got:\n%s\nwant output starting with %q", out, want)
	}
}

// TestStopIsGraceful checks that stop sends SIGTERM first: the container
// traps it and exits with its own code, well before the 10s kill.
func TestStopIsGraceful(t *testing.T) {
	removeNewContainers(t)
	id := runDetached(t, "sh", "-c", "trap 'exit 7' TERM; sleep 1000 & wait")

	// once sleep is running, sh has already set its trap
	for range 50 {
		b, err := os.ReadFile("/sys/fs/cgroup/orca/" + id + "/cgroup.procs")
		if err != nil {
			t.Fatal(err)
		}
		if len(strings.Fields(string(b))) >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	start := time.Now()
	orca(t, "stop", id)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("stop took %v, want the container to exit on SIGTERM", d)
	}

	// the shim records the exit code just after the container is gone
	var out string
	for range 50 {
		if out = orca(t, "containers"); strings.Contains(out, "Exited (7)") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("want the container to show Exited (7):\n%s", out)
}

// TestLogs checks that logs prints a detached container's stdout and stderr.
func TestLogs(t *testing.T) {
	removeNewContainers(t)
	id := runDetached(t, "sh", "-c", "echo to-stdout; echo to-stderr >&2")

	// the container may not have written anything yet
	var out string
	for range 50 {
		out = orca(t, "logs", id)
		if strings.Contains(out, "to-stdout\n") && strings.Contains(out, "to-stderr\n") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("logs is missing the container's output:\n%s", out)
}

// TestExec checks that exec runs inside the container, with its
// environment, and passes the command's exit code through.
func TestExec(t *testing.T) {
	removeNewContainers(t)
	fields := strings.Fields(orca(t, "run", "-d", "-e", "FOO=bar", testImage, "sleep", "1000"))
	id := fields[len(fields)-1]
	out := orca(t, "exec", id, "sh", "-c", "cat /proc/self/cgroup; echo $FOO")
	if !strings.Contains(out, "/orca/"+id) || !strings.HasSuffix(out, "bar\n") {
		t.Errorf("exec did not run in the container's cgroup with its env:\n%s", out)
	}

	err := exec.Command(orcaBin, "exec", id, "sh", "-c", "exit 3").Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Errorf("orca exec exited with %v, want exit status 3", err)
	}
}

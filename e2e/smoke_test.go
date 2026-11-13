//go:build e2e

// Package e2e drives the real orca binary. It needs root and network.
// Run it with `make e2e`.
package e2e

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const testImage = "busybox:musl"

var orcaBin string

// TestMain runs once before all tests: check root, pull the image.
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
	if out, err := exec.Command(orcaBin, "pull", testImage).CombinedOutput(); err != nil {
		fmt.Printf("pull failed: %v\n%s", err, out)
		os.Exit(1)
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
	if err != nil {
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

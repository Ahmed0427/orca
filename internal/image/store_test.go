package image

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/ahmed0427/orca/internal/registry"
	"golang.org/x/sys/unix"
)

func setupStore(t *testing.T) *Store {
	t.Helper()
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// saveFakeImage writes the smallest image Verify accepts:
// a config blob, one layer dir, and a manifest pointing at them.
func saveFakeImage(t *testing.T, s *Store, ref string) (manifestDigest, configDigest string) {
	t.Helper()
	diffID := "sha256:aaaaaaaaaaaaaaaa"
	config := []byte(fmt.Sprintf(`{"rootfs":{"diff_ids":[%q]}}`, diffID))
	configDigest = registry.Digest(config)
	if err := os.WriteFile(s.blobPath(configDigest), config, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.layerPath(layerID(diffID)), 0755); err != nil {
		t.Fatal(err)
	}
	manifest := []byte(fmt.Sprintf(`{"config":{"digest":%q}}`, configDigest))
	if err := s.saveManifest(ref, manifest); err != nil {
		t.Fatal(err)
	}
	return registry.Digest(manifest), configDigest
}

func TestSaveAndReadManifest(t *testing.T) {
	s := setupStore(t)
	ref := "docker.io/library/alpine:latest"
	manifestDigest, configDigest := saveFakeImage(t, s, ref)

	if !s.blobExists(manifestDigest) {
		t.Fatalf("manifest not stored as blob %s", manifestDigest)
	}
	m, err := s.readManifest(ref)
	if err != nil {
		t.Fatal(err)
	}
	if m.Config.Digest != configDigest {
		t.Errorf("config digest = %s, want %s", m.Config.Digest, configDigest)
	}
	images, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(images) != 1 || images[0] != ref {
		t.Errorf("s.List() = %v, want [%s]", images, ref)
	}
}

func TestReadManifestUnknownRef(t *testing.T) {
	s := setupStore(t)
	if _, err := s.readManifest("docker.io/library/nope:latest"); err == nil {
		t.Fatal("expected error for unknown ref")
	}
}

func TestPruneKeepsTaggedImage(t *testing.T) {
	s := setupStore(t)
	manifestDigest, configDigest := saveFakeImage(t, s, "docker.io/library/alpine:latest")

	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	if !s.blobExists(manifestDigest) || !s.blobExists(configDigest) {
		t.Fatal("prune deleted blobs of a tagged image")
	}
}

func TestRemoveImageWithSharedManifest(t *testing.T) {
	s := setupStore(t)
	// two names for the same image share one manifest blob
	manifestDigest, _ := saveFakeImage(t, s, "docker.io/library/alpine:latest")
	saveFakeImage(t, s, "docker.io/library/alpine:3")

	if err := s.Remove("docker.io/library/alpine:latest"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.readManifest("docker.io/library/alpine:3"); err != nil {
		t.Fatalf("other tag broken after remove: %v", err)
	}

	if err := s.Remove("docker.io/library/alpine:3"); err != nil {
		t.Fatal(err)
	}
	if s.blobExists(manifestDigest) {
		t.Error("manifest blob not pruned after last tag removed")
	}
}

func TestVerifyDetectsTamperedManifest(t *testing.T) {
	s := setupStore(t)
	ref := "docker.io/library/alpine:latest"
	manifestDigest, configDigest := saveFakeImage(t, s, ref)

	if err := s.Verify(ref); err != nil {
		t.Fatalf("fresh image failed verify: %v", err)
	}
	// still points at the valid config, so only the manifest hash check
	// can notice the bytes changed
	tampered := []byte(fmt.Sprintf(`{"config":{"digest":%q},"extra":1}`, configDigest))
	if err := os.WriteFile(s.blobPath(manifestDigest), tampered, 0644); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(ref); !errors.Is(err, ErrCorrupted) {
		t.Fatalf("Verify on tampered manifest = %v, want ErrCorrupted", err)
	}
}

func TestConcurrentSaveKeepsAllTags(t *testing.T) {
	s := setupStore(t)
	const n = 50
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ref := fmt.Sprintf("docker.io/library/img%d:latest", i)
			if err := s.saveManifest(ref, []byte(fmt.Sprintf(`{"n":%d}`, i))); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	images, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(images) != n {
		t.Errorf("got %d tags, want %d (concurrent saves overwrote each other)", len(images), n)
	}
}

func TestPruneKeepsImageThatFailsVerify(t *testing.T) {
	s := setupStore(t)
	ref := "docker.io/library/alpine:latest"
	manifestDigest, configDigest := saveFakeImage(t, s, ref)
	if err := os.RemoveAll(s.layerPath(layerID("sha256:aaaaaaaaaaaaaaaa"))); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(ref); err == nil {
		t.Fatal("want Verify to fail after deleting the layer")
	}

	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	if !s.blobExists(manifestDigest) || !s.blobExists(configDigest) {
		t.Fatal("prune deleted blobs of a tagged image that fails Verify")
	}
}

func TestPruneWaitsForRunningPull(t *testing.T) {
	s := setupStore(t)
	unlock, err := s.lock("gc.lock", unix.LOCK_SH) // what Pull holds
	if err != nil {
		t.Fatal(err)
	}
	half := s.blobPath("sha256:half-downloaded")
	if err := os.WriteFile(half, nil, 0644); err != nil {
		t.Fatal(err)
	}

	done := make(chan error)
	go func() { done <- s.Prune() }()
	select {
	case err := <-done:
		t.Fatalf("prune ran while a pull was in progress (err: %v)", err)
	case <-time.After(100 * time.Millisecond):
	}
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if s.blobExists("sha256:half-downloaded") {
		t.Error("prune didn't delete the leftover blob once the pull ended")
	}
}

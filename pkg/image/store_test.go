package image

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"testing"
)

// setupStore points the store at a fresh temp dir for one test.
func setupStore(t *testing.T) {
	t.Helper()
	old := BasePath
	BasePath = t.TempDir() // deleted automatically after the test
	t.Cleanup(func() { BasePath = old })
	if err := EnsureDirs(); err != nil {
		t.Fatal(err)
	}
}

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// saveFakeImage writes the smallest image VerifyImage accepts:
// a config blob, one layer dir, and a manifest pointing at them.
func saveFakeImage(t *testing.T, ref string) (manifestDigest, configDigest string) {
	t.Helper()
	diffID := "sha256:aaaaaaaaaaaaaaaa"
	config := []byte(fmt.Sprintf(`{"rootfs":{"diff_ids":[%q]}}`, diffID))
	configDigest = digestOf(config)
	if err := os.WriteFile(BlobPath(configDigest), config, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(LayerPath(LayerID(diffID)), 0755); err != nil {
		t.Fatal(err)
	}
	manifest := []byte(fmt.Sprintf(`{"config":{"digest":%q}}`, configDigest))
	if err := SaveManifest(ref, manifest); err != nil {
		t.Fatal(err)
	}
	return digestOf(manifest), configDigest
}

func TestSaveAndReadManifest(t *testing.T) {
	setupStore(t)
	ref := "docker.io/library/alpine:latest"
	manifestDigest, configDigest := saveFakeImage(t, ref)

	if !BlobExists(manifestDigest) {
		t.Fatalf("manifest not stored as blob %s", manifestDigest)
	}
	m, err := ReadManifest(ref)
	if err != nil {
		t.Fatal(err)
	}
	if m.Config.Digest != configDigest {
		t.Errorf("config digest = %s, want %s", m.Config.Digest, configDigest)
	}
	images, err := ListImages()
	if err != nil {
		t.Fatal(err)
	}
	if len(images) != 1 || images[0] != ref {
		t.Errorf("ListImages() = %v, want [%s]", images, ref)
	}
}

func TestReadManifestUnknownRef(t *testing.T) {
	setupStore(t)
	if _, err := ReadManifest("docker.io/library/nope:latest"); err == nil {
		t.Fatal("expected error for unknown ref")
	}
}

func TestPruneKeepsTaggedImage(t *testing.T) {
	setupStore(t)
	manifestDigest, configDigest := saveFakeImage(t, "docker.io/library/alpine:latest")

	if err := Prune(); err != nil {
		t.Fatal(err)
	}
	if !BlobExists(manifestDigest) || !BlobExists(configDigest) {
		t.Fatal("prune deleted blobs of a tagged image")
	}
}

func TestRemoveImageWithSharedManifest(t *testing.T) {
	setupStore(t)
	// two names for the same image share one manifest blob
	manifestDigest, _ := saveFakeImage(t, "docker.io/library/alpine:latest")
	saveFakeImage(t, "docker.io/library/alpine:3")

	if err := RemoveImage("docker.io/library/alpine:latest"); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadManifest("docker.io/library/alpine:3"); err != nil {
		t.Fatalf("other tag broken after remove: %v", err)
	}

	if err := RemoveImage("docker.io/library/alpine:3"); err != nil {
		t.Fatal(err)
	}
	if BlobExists(manifestDigest) {
		t.Error("manifest blob not pruned after last tag removed")
	}
}

func TestVerifyDetectsTamperedManifest(t *testing.T) {
	setupStore(t)
	ref := "docker.io/library/alpine:latest"
	manifestDigest, configDigest := saveFakeImage(t, ref)

	if err := VerifyImage(ref); err != nil {
		t.Fatalf("fresh image failed verify: %v", err)
	}
	// still points at the valid config, so only the manifest hash check
	// can notice the bytes changed
	tampered := []byte(fmt.Sprintf(`{"config":{"digest":%q},"extra":1}`, configDigest))
	if err := os.WriteFile(BlobPath(manifestDigest), tampered, 0644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyImage(ref); err == nil {
		t.Fatal("verify passed on tampered manifest")
	}
}

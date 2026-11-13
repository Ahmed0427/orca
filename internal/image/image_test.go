package image

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ahmed0427/orca/internal/registry"
)

func TestLayerDirsTopLayerFirst(t *testing.T) {
	s := setupStore(t)
	bottom, top := "sha256:111111111111aaaa", "sha256:222222222222aaaa"
	config := []byte(fmt.Sprintf(`{"rootfs":{"diff_ids":[%q,%q]}}`, bottom, top))
	configDigest := registry.Digest(config)
	if err := os.WriteFile(s.blobPath(configDigest), config, 0644); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{bottom, top} {
		if err := os.MkdirAll(s.layerPath(layerID(id)), 0755); err != nil {
			t.Fatal(err)
		}
	}
	ref := "docker.io/library/two:latest"
	manifest := []byte(fmt.Sprintf(`{"config":{"digest":%q}}`, configDigest))
	if err := s.saveManifest(ref, manifest); err != nil {
		t.Fatal(err)
	}

	img, err := s.Get(ref)
	if err != nil {
		t.Fatal(err)
	}
	dirs, err := img.LayerDirs()
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) != 2 || filepath.Base(dirs[0]) != "222222222222" || filepath.Base(dirs[1]) != "111111111111" {
		t.Errorf("LayerDirs() = %v, want top layer (2222...) first", dirs)
	}
}

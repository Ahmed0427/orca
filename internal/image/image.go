package image

import (
	"fmt"

	"github.com/ahmed0427/orca/internal/registry"
)

type Image struct {
	Ref      string
	Manifest *registry.Manifest
	Config   *registry.Config
	store    *Store
}

func (s *Store) Get(ref string) (*Image, error) {
	manifest, err := s.readManifest(ref)
	if err != nil {
		return nil, err
	}
	config, err := s.readConfig(manifest.Config.Digest)
	if err != nil {
		return nil, err
	}
	return &Image{Ref: ref, Manifest: manifest, Config: config, store: s}, nil
}

// LayerDirs returns the extracted layer folders, top layer first,
// which is the order overlayfs expects in lowerdir.
func (i *Image) LayerDirs() ([]string, error) {
	var dirs []string
	for _, diffID := range i.Config.Rootfs.DiffIDs {
		dir := i.store.layerPath(layerID(diffID))
		if !pathExists(dir) {
			return nil, fmt.Errorf("layer %s missing", dir)
		}
		dirs = append([]string{dir}, dirs...)
	}
	return dirs, nil
}

func (i *Image) Size() (int64, error) {
	manifestSize, err := i.store.manifestSize(i.Ref)
	if err != nil {
		return 0, err
	}
	configSize, err := i.store.configSize(i.Manifest.Config.Digest)
	if err != nil {
		return 0, err
	}
	total := manifestSize + configSize

	dirs, err := i.LayerDirs()
	if err != nil {
		return 0, err
	}
	for _, dir := range dirs {
		size, err := dirSize(dir)
		if err != nil {
			return 0, err
		}
		total += size
	}
	return total, nil
}

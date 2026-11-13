package image

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ahmed0427/orca/internal/registry"
	"golang.org/x/sys/unix"
)

func (s *Store) Pull(ref registry.Reference) error {
	// many pulls can run at once, but prune waits for them, because
	// their blobs and layers aren't tagged yet and would look unused
	unlock, err := s.lock("gc.lock", unix.LOCK_SH)
	if err != nil {
		return err
	}
	defer unlock()

	client, err := registry.NewClient(ref)
	if err != nil {
		return fmt.Errorf("failed to create client: %w", err)
	}

	tagOrDigest := ref.Tag
	if ref.Digest != "" {
		tagOrDigest = ref.Digest
	}
	manifestResult, err := client.Manifest(tagOrDigest)
	if err != nil {
		return fmt.Errorf("failed to get manifest: %w", err)
	}

	fullRef := ref.String()
	confDigest := manifestResult.Manifest.Config.Digest
	conf, confBytes, err := client.Config(confDigest, manifestResult.Manifest.Config.Size)
	if err != nil {
		return fmt.Errorf("failed to get config: %w", err)
	}

	if err := os.WriteFile(s.blobPath(confDigest), confBytes, 0644); err != nil {
		return fmt.Errorf("failed to write config blob: %w", err)
	}

	pre := []string{
		fmt.Sprintf("Pulling from %s", fullRef),
	}
	post := []string{
		fmt.Sprintf("Digest: %s", manifestResult.Digest),
		fmt.Sprintf("Status: Downloaded newer image for %s", fullRef),
	}
	mp := NewMultiProgress(pre, post)

	for _, l := range manifestResult.Manifest.Layers {
		if !s.blobExists(l.Digest) {
			title := strings.TrimPrefix(l.Digest, "sha256:")[:12]
			mp.AddTask(title, l.Digest, l.Size)
		}
	}
	mp.Render()

	for _, task := range mp.Tasks {
		err := func() error {
			// a temp name, so a parallel pull of the same layer never sees half a blob;
			// a failed download's temp file is deleted by the next prune
			dst, err := os.CreateTemp(filepath.Join(s.root, "blobs"), "tmp-")
			if err != nil {
				return fmt.Errorf("failed to create layer file: %w", err)
			}
			proxy := ProgressProxy{Task: task, Layout: mp, Writer: dst}
			if err := client.Blob(task.ID, task.Total, proxy); err != nil {
				dst.Close()
				return fmt.Errorf("failed to download layer %s: %w", task.ID, err)
			}
			if err := dst.Close(); err != nil {
				return err
			}
			return os.Rename(dst.Name(), s.blobPath(task.ID))
		}()
		if err != nil {
			return err
		}
	}

	fmt.Print("Extracting layers... ")

	for i, l := range manifestResult.Manifest.Layers {
		diffID := conf.Rootfs.DiffIDs[i]
		id := layerID(diffID)

		if !s.layerExists(id) {
			if err := s.unpackLayer(l.Digest, id); err != nil {
				return err
			}
		}
		_ = os.Remove(s.blobPath(l.Digest)) // only needed until extracted
	}

	// tag last, so a failed pull never leaves a listed but broken image
	if err := s.saveManifest(fullRef, manifestResult.RawBytes); err != nil {
		return fmt.Errorf("failed to write manifest: %w", err)
	}
	fmt.Println("Done")
	return nil
}

// unpackLayer extracts a downloaded layer blob into layers/<id>. It works
// in its own temp folder, so a parallel pull of the same layer can't mix
// files into it; whichever pull renames first wins.
func (s *Store) unpackLayer(blobDigest, id string) error {
	blob, err := os.Open(s.blobPath(blobDigest))
	if err != nil {
		return fmt.Errorf("failed to open layer blob %s: %w", blobDigest, err)
	}
	defer blob.Close()

	tmp, err := os.MkdirTemp(filepath.Join(s.root, "layers"), id+".tmp-")
	if err != nil {
		return fmt.Errorf("failed to create temp layer dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()    // nothing left to remove once renamed
	if err := os.Chmod(tmp, 0755); err != nil { // MkdirTemp makes it 0700
		return err
	}
	if err := extractLayer(blob, tmp); err != nil {
		return fmt.Errorf("failed extracting layer %s: %w", id, err)
	}
	if err := os.Rename(tmp, s.layerPath(id)); err != nil && !s.layerExists(id) {
		return fmt.Errorf("failed committing layer %s: %w", id, err)
	}
	return nil
}

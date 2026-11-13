package image

import (
	"fmt"
	"os"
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
			dst, err := os.Create(s.blobPath(task.ID))
			if err != nil {
				return fmt.Errorf("failed to create layer file: %w", err)
			}
			proxy := ProgressProxy{Task: task, Layout: mp, Writer: dst}
			if err := client.Blob(task.ID, task.Total, proxy); err != nil {
				dst.Close()
				return fmt.Errorf("failed to download layer %s: %w", task.ID, err)
			}
			return dst.Close()
		}()
		if err != nil {
			return err
		}
	}

	fmt.Print("Extracting layers... ")

	for i, l := range manifestResult.Manifest.Layers {
		diffID := conf.Rootfs.DiffIDs[i]
		id := layerID(diffID)

		if s.layerExists(id) {
			_ = os.Remove(s.blobPath(l.Digest))
			continue
		}

		blobFile, err := os.Open(s.blobPath(l.Digest))
		if err != nil {
			return fmt.Errorf("failed to open layer blob %s: %w", l.Digest, err)
		}

		tmpPath := s.layerPath(id) + ".tmp"
		_ = os.RemoveAll(tmpPath)

		if err := os.MkdirAll(tmpPath, 0755); err != nil {
			blobFile.Close()
			return fmt.Errorf("failed to create temp layer dir: %w", err)
		}

		if err := extractLayer(blobFile, tmpPath); err != nil {
			blobFile.Close()
			_ = os.RemoveAll(tmpPath)
			return fmt.Errorf("failed extracting layer %s: %w", id, err)
		}
		blobFile.Close()

		if err := os.Rename(tmpPath, s.layerPath(id)); err != nil {
			_ = os.RemoveAll(tmpPath)
			return fmt.Errorf("failed committing layer %s: %w", id, err)
		}

		_ = os.Remove(s.blobPath(l.Digest))
	}

	// tag last, so a failed pull never leaves a listed but broken image
	if err := s.saveManifest(fullRef, manifestResult.RawBytes); err != nil {
		return fmt.Errorf("failed to write manifest: %w", err)
	}
	fmt.Println("Done")
	return nil
}

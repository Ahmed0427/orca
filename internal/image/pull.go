package image

import (
	"fmt"
	"os"
	"strings"

	"github.com/ahmed0427/orca/internal/registry"
)

func (s *Store) Pull(ref registry.Reference) error {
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
	if err := s.SaveManifest(fullRef, manifestResult.RawBytes); err != nil {
		return fmt.Errorf("failed to write manifest: %w", err)
	}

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
			defer dst.Close()

			proxy := ProgressProxy{Task: task, Layout: mp, Writer: dst}
			if err := client.Blob(task.ID, task.Total, proxy); err != nil {
				return fmt.Errorf("failed to download layer %s: %w", task.ID, err)
			}
			return nil
		}()
		if err != nil {
			return err
		}
	}

	fmt.Print("Extracting layers... ")

	for i, l := range manifestResult.Manifest.Layers {
		diffID := conf.Rootfs.DiffIds[i]
		id := LayerID(diffID)

		if s.layerExists(id) {
			_ = os.Remove(s.blobPath(l.Digest))
			continue
		}

		blobFile, err := os.Open(s.blobPath(l.Digest))
		if err != nil {
			return fmt.Errorf("failed to open layer blob %s: %w", l.Digest, err)
		}

		tmpPath := s.LayerPath(id) + ".tmp"
		_ = os.RemoveAll(tmpPath)

		if err := os.MkdirAll(tmpPath, 0755); err != nil {
			blobFile.Close()
			return fmt.Errorf("failed to create temp layer dir: %w", err)
		}

		if err := ExtractLayerTGZ(blobFile, tmpPath); err != nil {
			blobFile.Close()
			_ = os.RemoveAll(tmpPath)
			return fmt.Errorf("failed extracting layer %s: %w", id, err)
		}
		blobFile.Close()

		if err := os.Rename(tmpPath, s.LayerPath(id)); err != nil {
			_ = os.RemoveAll(tmpPath)
			return fmt.Errorf("failed committing layer %s: %w", id, err)
		}

		_ = os.Remove(s.blobPath(l.Digest))
	}

	fmt.Println("Done")
	return nil

}

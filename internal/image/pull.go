package image

import (
	"fmt"
	"os"
	"strings"

	"github.com/ahmed0427/orca/internal/progress"
	"github.com/ahmed0427/orca/internal/registry"
)

func PullImage(target string) error {
	host, namespace, repo, tag := registry.ParseImageTarget(target)

	client, err := registry.NewClient(host, namespace, repo)
	if err != nil {
		return fmt.Errorf("failed to create client: %w", err)
	}

	manifestResult, err := client.GetManifest(tag)
	if err != nil {
		return fmt.Errorf("failed to get manifest: %w", err)
	}

	fullRef := registry.FullRef(host, namespace, repo, tag)
	if err := SaveManifest(fullRef, manifestResult.RawBytes); err != nil {
		return fmt.Errorf("failed to write manifest: %w", err)
	}

	confDigest := manifestResult.Manifest.Config.Digest
	conf, confBytes, err := client.GetConfig(confDigest, manifestResult.Manifest.Config.Size)
	if err != nil {
		return fmt.Errorf("failed to get config: %w", err)
	}

	if err := os.WriteFile(BlobPath(confDigest), confBytes, 0644); err != nil {
		return fmt.Errorf("failed to write config blob: %w", err)
	}

	pre := []string{
		fmt.Sprintf("Pulling from %s", fullRef),
	}
	post := []string{
		fmt.Sprintf("Digest: %s", manifestResult.Digest),
		fmt.Sprintf("Status: Downloaded newer image for %s", fullRef),
	}
	mp := progress.NewMultiProgress(pre, post)

	for _, l := range manifestResult.Manifest.Layers {
		if !BlobExists(l.Digest) {
			title := strings.TrimPrefix(l.Digest, "sha256:")[:12]
			mp.AddTask(title, l.Digest, l.Size)
		}
	}
	mp.Render()

	for _, task := range mp.Tasks {
		err := func() error {
			dst, err := os.Create(BlobPath(task.ID))
			if err != nil {
				return fmt.Errorf("failed to create layer file: %w", err)
			}
			defer dst.Close()

			proxy := progress.ProgressProxy{Task: task, Layout: mp, Writer: dst}
			if err := client.DownloadLayer(task.ID, task.Total, proxy); err != nil {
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

		if LayerExists(id) {
			_ = os.Remove(BlobPath(l.Digest))
			continue
		}

		blobFile, err := os.Open(BlobPath(l.Digest))
		if err != nil {
			return fmt.Errorf("failed to open layer blob %s: %w", l.Digest, err)
		}

		tmpPath := LayerPath(id) + ".tmp"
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

		if err := os.Rename(tmpPath, LayerPath(id)); err != nil {
			_ = os.RemoveAll(tmpPath)
			return fmt.Errorf("failed committing layer %s: %w", id, err)
		}

		_ = os.Remove(BlobPath(l.Digest))
	}

	fmt.Println("Done")
	return nil

}

package image

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// BasePath is a var (not const) so tests can point it at a temp dir.
var BasePath = "/var/orca"

func BlobPath(digest string) string  { return filepath.Join(BasePath, "blobs", digest) }
func LayerPath(id string) string     { return filepath.Join(BasePath, "layers", id) }
func ContainerPath(id string) string { return filepath.Join(BasePath, "containers", id) }

func PathExists(path string) bool    { _, err := os.Stat(path); return err == nil }
func BlobExists(digest string) bool  { return PathExists(BlobPath(digest)) }
func LayerExists(id string) bool     { return PathExists(LayerPath(id)) }
func ContainerExists(id string) bool { return PathExists(ContainerPath(id)) }

func LayerID(diffID string) string { return strings.TrimPrefix(diffID, "sha256:")[:12] }

func FullRef(registry, namespace, repo, tag string) string {
	return fmt.Sprintf("%s/%s/%s:%s", registry, namespace, repo, tag)
}

// tags.json maps image refs ("docker.io/library/alpine:latest") to the
// digest of their manifest. The manifest itself is stored as a normal blob.
func tagsFile() string { return filepath.Join(BasePath, "tags.json") }

func readTags() (map[string]string, error) {
	tags := map[string]string{}
	b, err := os.ReadFile(tagsFile())
	if os.IsNotExist(err) {
		return tags, nil // no images pulled yet
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read tags: %w", err)
	}
	if err := json.Unmarshal(b, &tags); err != nil {
		return nil, fmt.Errorf("corrupted tags file: %w", err)
	}
	return tags, nil
}

// writeTags writes to a temp file and renames it over tags.json.
// rename is atomic, so a crash can't leave a half-written file.
func writeTags(tags map[string]string) error {
	b, err := json.MarshalIndent(tags, "", "  ")
	if err != nil {
		return err
	}
	tmp := tagsFile() + ".tmp"
	if err := os.WriteFile(tmp, b, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, tagsFile())
}

func resolveTag(ref string) (string, error) {
	tags, err := readTags()
	if err != nil {
		return "", err
	}
	digest, ok := tags[ref]
	if !ok {
		return "", fmt.Errorf("image not found")
	}
	return digest, nil
}

func EnsureDirs() error {
	dirs := []string{
		BasePath,
		filepath.Join(BasePath, "blobs"),
		filepath.Join(BasePath, "layers"),
		filepath.Join(BasePath, "containers"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0755); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", d, err)
		}
	}
	return nil
}

func DirSize(path string) (int64, error) {
	var size int64

	err := filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		if !info.IsDir() {
			size += info.Size()
		}

		return nil
	})

	return size, err
}

func ImageSize(ref string) (int64, error) {
	manifest, err := ReadManifest(ref)
	if err != nil {
		return 0, err
	}

	config, err := ReadConfig(manifest.Config.Digest)
	if err != nil {
		return 0, err
	}

	manifestSize, err := GetManifestSize(ref)
	if err != nil {
		return 0, err
	}
	configSize, err := GetConfigSize(manifest.Config.Digest)
	if err != nil {
		return 0, err
	}

	var total int64 = manifestSize + configSize

	for _, diffID := range config.Rootfs.DiffIds {
		size, err := DirSize(LayerPath(LayerID(diffID)))
		if err != nil {
			return 0, err
		}

		total += size
	}

	return total, nil
}

func ListImages() ([]string, error) {
	tags, err := readTags()
	if err != nil {
		return nil, err
	}
	var images []string
	for ref := range tags {
		images = append(images, ref)
	}
	sort.Strings(images) // map iteration order is random in Go
	return images, nil
}

// SaveManifest stores the manifest as a blob named by its sha256,
// then points ref at that digest.
func SaveManifest(ref string, raw []byte) error {
	sum := sha256.Sum256(raw)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	if err := os.WriteFile(BlobPath(digest), raw, 0644); err != nil {
		return fmt.Errorf("failed to write manifest blob: %w", err)
	}
	tags, err := readTags()
	if err != nil {
		return err
	}
	tags[ref] = digest
	return writeTags(tags)
}

func ReadManifest(ref string) (*ManifestResponse, error) {
	digest, err := resolveTag(ref)
	if err != nil {
		return nil, err
	}
	manifestBytes, err := os.ReadFile(BlobPath(digest))
	if err != nil {
		return nil, fmt.Errorf("image corrupted: manifest blob missing: %w", err)
	}
	manifest := &ManifestResponse{}
	if err := json.Unmarshal(manifestBytes, manifest); err != nil {
		return nil, fmt.Errorf("image corrupted: invalid manifest JSON: %w", err)
	}

	return manifest, nil
}

func GetManifestSize(ref string) (int64, error) {
	digest, err := resolveTag(ref)
	if err != nil {
		return 0, err
	}
	info, err := os.Stat(BlobPath(digest))
	if err != nil {
		return 0, fmt.Errorf("failed to get manifest size: %w", err)
	}
	return info.Size(), nil
}

func ReadConfig(digest string) (*ConfigBlob, error) {
	configBytes, err := os.ReadFile(BlobPath(digest))
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}
	config := &ConfigBlob{}
	if err := json.Unmarshal(configBytes, config); err != nil {
		return nil, fmt.Errorf("image corrupted: invalid config JSON: %w", err)
	}
	return config, nil
}

func GetConfigSize(digest string) (int64, error) {
	info, err := os.Stat(BlobPath(digest))
	if err != nil {
		return 0, fmt.Errorf("failed to get config file size: %w", err)
	}
	return info.Size(), nil
}

// verifyBlob checks that a blob's content still hashes to its name.
func verifyBlob(kind, digest string) error {
	f, err := os.Open(BlobPath(digest))
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("image corrupted: %s blob missing: %w", kind, err)
		}
		return fmt.Errorf("failed to open %s blob: %w", kind, err)
	}
	defer f.Close()

	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return fmt.Errorf("failed to hash %s blob: %w", kind, err)
	}

	if hex.EncodeToString(hash.Sum(nil)) != strings.TrimPrefix(digest, "sha256:") {
		return fmt.Errorf("image corrupted: %s hash mismatch", kind)
	}
	return nil
}

func VerifyImage(ref string) error {
	manifestDigest, err := resolveTag(ref)
	if err != nil {
		return err
	}
	if err := verifyBlob("manifest", manifestDigest); err != nil {
		return err
	}

	manifest, err := ReadManifest(ref)
	if err != nil {
		return err
	}
	if err := verifyBlob("config", manifest.Config.Digest); err != nil {
		return err
	}

	config, err := ReadConfig(manifest.Config.Digest)
	if err != nil {
		return err
	}

	for _, diffID := range config.Rootfs.DiffIds {
		id := LayerID(diffID)
		if !PathExists(LayerPath(id)) {
			return fmt.Errorf("image corrupted: missing layer directory with ID: %s", id)
		}
	}
	return nil
}

func RemoveImage(ref string) error {
	tags, err := readTags()
	if err != nil {
		return err
	}
	if _, ok := tags[ref]; !ok {
		return fmt.Errorf("image tag %s does not exist", ref)
	}
	delete(tags, ref)
	if err := writeTags(tags); err != nil {
		return fmt.Errorf("failed to remove tag %s: %w", ref, err)
	}
	fmt.Printf("Untagged: %s\n", ref)
	deleted, err := PruneVerbose()
	if err != nil {
		return fmt.Errorf("prune failed: %w", err)
	}
	for _, d := range deleted {
		fmt.Printf("Deleted: %s\n", d)
	}

	return nil
}

func Prune() error {
	_, err := PruneVerbose()
	return err
}

func PruneVerbose() ([]string, error) {
	deleted := make([]string, 0)
	activeBlobs := make(map[string]bool)
	activeLayers := make(map[string]bool)

	tags, err := readTags()
	if err != nil {
		return nil, err
	}

	for ref, manifestDigest := range tags {
		if err := VerifyImage(ref); err != nil {
			continue
		}
		manifest, err := ReadManifest(ref)
		if err != nil {
			continue
		}

		activeBlobs[manifestDigest] = true
		activeBlobs[manifest.Config.Digest] = true
		config, err := ReadConfig(manifest.Config.Digest)
		if err != nil {
			continue
		}

		for _, diffID := range config.Rootfs.DiffIds {
			activeLayers[LayerID(diffID)] = true
		}
	}

	blobsDir := filepath.Join(BasePath, "blobs")
	if PathExists(blobsDir) {
		blobs, err := os.ReadDir(blobsDir)
		if err == nil {
			for _, b := range blobs {
				if !activeBlobs[b.Name()] {
					_ = os.Remove(filepath.Join(blobsDir, b.Name()))
				}
			}
		}
	}

	layersDir := filepath.Join(BasePath, "layers")
	if PathExists(layersDir) {
		layers, err := os.ReadDir(layersDir)
		if err == nil {
			for _, l := range layers {
				if !activeLayers[l.Name()] {
					err = os.RemoveAll(filepath.Join(layersDir, l.Name()))
					if err == nil {
						deleted = append(deleted, l.Name())
					}
				}
			}
		}
	}
	return deleted, nil
}

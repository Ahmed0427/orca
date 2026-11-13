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

	"github.com/ahmed0427/orca/internal/registry"
	"golang.org/x/sys/unix"
)

type Store struct {
	root string
}

func (s *Store) blobPath(digest string) string { return filepath.Join(s.root, "blobs", digest) }
func (s *Store) LayerPath(id string) string    { return filepath.Join(s.root, "layers", id) }

func PathExists(path string) bool              { _, err := os.Stat(path); return err == nil }
func (s *Store) blobExists(digest string) bool { return PathExists(s.blobPath(digest)) }
func (s *Store) layerExists(id string) bool    { return PathExists(s.LayerPath(id)) }

func LayerID(diffID string) string { return strings.TrimPrefix(diffID, "sha256:")[:12] }

// tags.json maps image refs ("docker.io/library/alpine:latest") to the
// digest of their manifest. The manifest itself is stored as a normal blob.
func (s *Store) tagsFile() string { return filepath.Join(s.root, "tags.json") }

func (s *Store) readTags() (map[string]string, error) {
	tags := map[string]string{}
	b, err := os.ReadFile(s.tagsFile())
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
func (s *Store) writeTags(tags map[string]string) error {
	b, err := json.MarshalIndent(tags, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.tagsFile() + ".tmp"
	if err := os.WriteFile(tmp, b, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, s.tagsFile())
}

// lockTags takes an exclusive lock that's released when unlock is called.
// The lock is on a separate file because writeTags replaces tags.json.
func (s *Store) lockTags() (unlock func(), err error) {
	f, err := os.OpenFile(filepath.Join(s.root, "tags.lock"), os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

func (s *Store) resolveTag(ref string) (string, error) {
	tags, err := s.readTags()
	if err != nil {
		return "", err
	}
	digest, ok := tags[ref]
	if !ok {
		return "", fmt.Errorf("image not found")
	}
	return digest, nil
}

func OpenStore(root string) (*Store, error) {
	for _, d := range []string{"blobs", "layers"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0755); err != nil {
			return nil, fmt.Errorf("failed to create directory %s: %w", d, err)
		}
	}
	return &Store{root: root}, nil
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

func (s *Store) Size(ref string) (int64, error) {
	manifest, err := s.ReadManifest(ref)
	if err != nil {
		return 0, err
	}

	config, err := s.ReadConfig(manifest.Config.Digest)
	if err != nil {
		return 0, err
	}

	manifestSize, err := s.manifestSize(ref)
	if err != nil {
		return 0, err
	}
	configSize, err := s.configSize(manifest.Config.Digest)
	if err != nil {
		return 0, err
	}

	var total int64 = manifestSize + configSize

	for _, diffID := range config.Rootfs.DiffIds {
		size, err := DirSize(s.LayerPath(LayerID(diffID)))
		if err != nil {
			return 0, err
		}

		total += size
	}

	return total, nil
}

func (s *Store) List() ([]string, error) {
	tags, err := s.readTags()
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
func (s *Store) SaveManifest(ref string, raw []byte) error {
	sum := sha256.Sum256(raw)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	if err := os.WriteFile(s.blobPath(digest), raw, 0644); err != nil {
		return fmt.Errorf("failed to write manifest blob: %w", err)
	}
	unlock, err := s.lockTags()
	if err != nil {
		return err
	}
	defer unlock()
	tags, err := s.readTags()
	if err != nil {
		return err
	}
	tags[ref] = digest
	return s.writeTags(tags)
}

func (s *Store) ReadManifest(ref string) (*registry.Manifest, error) {
	digest, err := s.resolveTag(ref)
	if err != nil {
		return nil, err
	}
	manifestBytes, err := os.ReadFile(s.blobPath(digest))
	if err != nil {
		return nil, fmt.Errorf("image corrupted: manifest blob missing: %w", err)
	}
	manifest := &registry.Manifest{}
	if err := json.Unmarshal(manifestBytes, manifest); err != nil {
		return nil, fmt.Errorf("image corrupted: invalid manifest JSON: %w", err)
	}

	return manifest, nil
}

func (s *Store) manifestSize(ref string) (int64, error) {
	digest, err := s.resolveTag(ref)
	if err != nil {
		return 0, err
	}
	info, err := os.Stat(s.blobPath(digest))
	if err != nil {
		return 0, fmt.Errorf("failed to get manifest size: %w", err)
	}
	return info.Size(), nil
}

func (s *Store) ReadConfig(digest string) (*registry.Config, error) {
	configBytes, err := os.ReadFile(s.blobPath(digest))
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}
	config := &registry.Config{}
	if err := json.Unmarshal(configBytes, config); err != nil {
		return nil, fmt.Errorf("image corrupted: invalid config JSON: %w", err)
	}
	return config, nil
}

func (s *Store) configSize(digest string) (int64, error) {
	info, err := os.Stat(s.blobPath(digest))
	if err != nil {
		return 0, fmt.Errorf("failed to get config file size: %w", err)
	}
	return info.Size(), nil
}

func (s *Store) verifyBlob(kind, digest string) error {
	f, err := os.Open(s.blobPath(digest))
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

func (s *Store) Verify(ref string) error {
	manifestDigest, err := s.resolveTag(ref)
	if err != nil {
		return err
	}
	if err := s.verifyBlob("manifest", manifestDigest); err != nil {
		return err
	}

	manifest, err := s.ReadManifest(ref)
	if err != nil {
		return err
	}
	if err := s.verifyBlob("config", manifest.Config.Digest); err != nil {
		return err
	}

	config, err := s.ReadConfig(manifest.Config.Digest)
	if err != nil {
		return err
	}

	for _, diffID := range config.Rootfs.DiffIds {
		id := LayerID(diffID)
		if !PathExists(s.LayerPath(id)) {
			return fmt.Errorf("image corrupted: missing layer directory with ID: %s", id)
		}
	}
	return nil
}

func (s *Store) Remove(ref string) error {
	unlock, err := s.lockTags()
	if err != nil {
		return err
	}
	defer unlock()
	tags, err := s.readTags()
	if err != nil {
		return err
	}
	if _, ok := tags[ref]; !ok {
		return fmt.Errorf("image tag %s does not exist", ref)
	}
	delete(tags, ref)
	if err := s.writeTags(tags); err != nil {
		return fmt.Errorf("failed to remove tag %s: %w", ref, err)
	}
	fmt.Printf("Untagged: %s\n", ref)
	deleted, err := s.prune()
	if err != nil {
		return fmt.Errorf("prune failed: %w", err)
	}
	for _, d := range deleted {
		fmt.Printf("Deleted: %s\n", d)
	}

	return nil
}

func (s *Store) Prune() error {
	_, err := s.prune()
	return err
}

func (s *Store) prune() ([]string, error) {
	deleted := make([]string, 0)
	activeBlobs := make(map[string]bool)
	activeLayers := make(map[string]bool)

	tags, err := s.readTags()
	if err != nil {
		return nil, err
	}

	for ref, manifestDigest := range tags {
		if err := s.Verify(ref); err != nil {
			continue
		}
		manifest, err := s.ReadManifest(ref)
		if err != nil {
			continue
		}

		activeBlobs[manifestDigest] = true
		activeBlobs[manifest.Config.Digest] = true
		config, err := s.ReadConfig(manifest.Config.Digest)
		if err != nil {
			continue
		}

		for _, diffID := range config.Rootfs.DiffIds {
			activeLayers[LayerID(diffID)] = true
		}
	}

	blobsDir := filepath.Join(s.root, "blobs")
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

	layersDir := filepath.Join(s.root, "layers")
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

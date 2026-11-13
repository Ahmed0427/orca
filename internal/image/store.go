package image

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ahmed0427/orca/internal/registry"
	"golang.org/x/sys/unix"
)

// ErrCorrupted means an image on disk is damaged and should be pulled again.
var ErrCorrupted = errors.New("image corrupted")

type Store struct {
	root string
}

func (s *Store) blobPath(digest string) string { return filepath.Join(s.root, "blobs", digest) }
func (s *Store) layerPath(id string) string    { return filepath.Join(s.root, "layers", id) }

func pathExists(path string) bool              { _, err := os.Stat(path); return err == nil }
func (s *Store) blobExists(digest string) bool { return pathExists(s.blobPath(digest)) }
func (s *Store) layerExists(id string) bool    { return pathExists(s.layerPath(id)) }

func layerID(diffID string) string { return strings.TrimPrefix(diffID, "sha256:")[:12] }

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

// lock takes a flock on the file root/name, released when unlock is called.
// how is unix.LOCK_EX (one holder) or unix.LOCK_SH (many holders).
// Tags use tags.lock, not tags.json, because writeTags replaces tags.json.
func (s *Store) lock(name string, how int) (unlock func(), err error) {
	f, err := os.OpenFile(filepath.Join(s.root, name), os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), how); err != nil {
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

func dirSize(path string) (int64, error) {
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

// saveManifest stores the manifest as a blob named by its sha256,
// then points ref at that digest.
func (s *Store) saveManifest(ref string, raw []byte) error {
	digest := registry.Digest(raw)
	if err := os.WriteFile(s.blobPath(digest), raw, 0644); err != nil {
		return fmt.Errorf("failed to write manifest blob: %w", err)
	}
	unlock, err := s.lock("tags.lock", unix.LOCK_EX)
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

func (s *Store) readManifest(ref string) (*registry.Manifest, error) {
	digest, err := s.resolveTag(ref)
	if err != nil {
		return nil, err
	}
	manifestBytes, err := os.ReadFile(s.blobPath(digest))
	if err != nil {
		return nil, fmt.Errorf("%w: manifest blob missing: %w", ErrCorrupted, err)
	}
	manifest := &registry.Manifest{}
	if err := json.Unmarshal(manifestBytes, manifest); err != nil {
		return nil, fmt.Errorf("%w: invalid manifest JSON: %w", ErrCorrupted, err)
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

func (s *Store) readConfig(digest string) (*registry.Config, error) {
	configBytes, err := os.ReadFile(s.blobPath(digest))
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}
	config := &registry.Config{}
	if err := json.Unmarshal(configBytes, config); err != nil {
		return nil, fmt.Errorf("%w: invalid config JSON: %w", ErrCorrupted, err)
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
			return fmt.Errorf("%w: %s blob missing: %w", ErrCorrupted, kind, err)
		}
		return fmt.Errorf("failed to open %s blob: %w", kind, err)
	}
	defer f.Close()

	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return fmt.Errorf("failed to hash %s blob: %w", kind, err)
	}

	if hex.EncodeToString(hash.Sum(nil)) != strings.TrimPrefix(digest, "sha256:") {
		return fmt.Errorf("%w: %s hash mismatch", ErrCorrupted, kind)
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

	manifest, err := s.readManifest(ref)
	if err != nil {
		return err
	}
	if err := s.verifyBlob("config", manifest.Config.Digest); err != nil {
		return err
	}

	config, err := s.readConfig(manifest.Config.Digest)
	if err != nil {
		return err
	}

	for _, diffID := range config.Rootfs.DiffIDs {
		id := layerID(diffID)
		if !pathExists(s.layerPath(id)) {
			return fmt.Errorf("%w: missing layer directory with ID: %s", ErrCorrupted, id)
		}
	}
	return nil
}

func (s *Store) Remove(ref string) error {
	if err := s.untag(ref); err != nil {
		return err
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

// untag holds the tags lock only while editing tags. Holding it during
// prune would deadlock with a Pull that holds gc.lock and waits for it.
func (s *Store) untag(ref string) error {
	unlock, err := s.lock("tags.lock", unix.LOCK_EX)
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
	return nil
}

func (s *Store) Prune() error {
	_, err := s.prune()
	return err
}

func (s *Store) prune() ([]string, error) {
	unlock, err := s.lock("gc.lock", unix.LOCK_EX)
	if err != nil {
		return nil, err
	}
	defer unlock()

	deleted := make([]string, 0)
	activeBlobs := make(map[string]bool)
	activeLayers := make(map[string]bool)

	tags, err := s.readTags()
	if err != nil {
		return nil, err
	}

	// A damaged image keeps whatever it still has until it's removed,
	// so a failed read only stops marking more of it.
	for ref, manifestDigest := range tags {
		activeBlobs[manifestDigest] = true
		manifest, err := s.readManifest(ref)
		if err != nil {
			continue
		}
		activeBlobs[manifest.Config.Digest] = true
		config, err := s.readConfig(manifest.Config.Digest)
		if err != nil {
			continue
		}

		for _, diffID := range config.Rootfs.DiffIDs {
			activeLayers[layerID(diffID)] = true
		}
	}

	blobsDir := filepath.Join(s.root, "blobs")
	blobs, err := os.ReadDir(blobsDir)
	if err != nil {
		return nil, err
	}
	for _, b := range blobs {
		if !activeBlobs[b.Name()] {
			if err := os.Remove(filepath.Join(blobsDir, b.Name())); err != nil {
				return deleted, err
			}
		}
	}

	layersDir := filepath.Join(s.root, "layers")
	layers, err := os.ReadDir(layersDir)
	if err != nil {
		return nil, err
	}
	for _, l := range layers {
		if !activeLayers[l.Name()] {
			if err := os.RemoveAll(filepath.Join(layersDir, l.Name())); err != nil {
				return deleted, err
			}
			deleted = append(deleted, l.Name())
		}
	}
	return deleted, nil
}

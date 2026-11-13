package image

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func extractLayer(compressedStream io.Reader, targetDir string) error {
	uncompressedStream, err := gzip.NewReader(compressedStream)
	if err != nil {
		return fmt.Errorf("failed to create gzip reader: %w", err)
	}
	defer uncompressedStream.Close()

	tarReader := tar.NewReader(uncompressedStream)
	const opaqueAttr = "trusted.overlay.opaque"

	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("failed to read tar header: %w", err)
		}

		target, err := safeJoin(targetDir, header.Name)
		if err != nil {
			return err
		}
		baseName := filepath.Base(target)
		targetDirPath := filepath.Dir(target)

		if baseName == ".wh..wh..opq" {
			if err := os.MkdirAll(targetDirPath, 0755); err != nil {
				return fmt.Errorf("failed to create parent for opaque directory: %w", err)
			}
			if err := unix.Setxattr(targetDirPath, opaqueAttr, []byte{'y'}, 0); err != nil {
				return fmt.Errorf("failed to set opaque xattr on %s: %w", targetDirPath, err)
			}
			continue
		}

		if strings.HasPrefix(baseName, ".wh.") {
			realFileName := strings.TrimPrefix(baseName, ".wh.")
			targetPath := filepath.Join(targetDirPath, realFileName)
			if err := os.MkdirAll(targetDirPath, 0755); err != nil {
				return fmt.Errorf("failed to create parent directory for whiteout: %w", err)
			}
			if err := unix.Mknod(targetPath, unix.S_IFCHR|0600, int(unix.Mkdev(0, 0))); err != nil {
				return fmt.Errorf("failed to create whiteout device at %s: %w", targetPath, err)
			}
			continue
		}

		// a later entry replaces an earlier one; removing it first also
		// means nothing below writes through a symlink at target
		if info, err := os.Lstat(target); err == nil && (!info.IsDir() || header.Typeflag != tar.TypeDir) {
			if err := os.RemoveAll(target); err != nil {
				return fmt.Errorf("failed to replace %s: %w", target, err)
			}
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, header.FileInfo().Mode()); err != nil {
				return fmt.Errorf("failed to create directory: %w", err)
			}

		case tar.TypeReg:
			if err := os.MkdirAll(targetDirPath, 0755); err != nil {
				return fmt.Errorf("failed to create parent directory: %w", err)
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_RDWR|os.O_TRUNC, header.FileInfo().Mode())
			if err != nil {
				return fmt.Errorf("failed to create file: %w", err)
			}
			if _, err := io.Copy(f, tarReader); err != nil {
				f.Close()
				return fmt.Errorf("failed to copy file contents: %w", err)
			}
			if err := f.Close(); err != nil {
				return fmt.Errorf("failed to write file: %w", err)
			}

		case tar.TypeSymlink:
			if err := os.MkdirAll(targetDirPath, 0755); err != nil {
				return fmt.Errorf("failed to create parent directory: %w", err)
			}
			if err := os.Symlink(header.Linkname, target); err != nil {
				return fmt.Errorf("failed to create symlink: %w", err)
			}

		case tar.TypeLink:
			old, err := safeJoin(targetDir, header.Linkname)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(targetDirPath, 0755); err != nil {
				return fmt.Errorf("failed to create parent directory: %w", err)
			}
			if err := os.Link(old, target); err != nil {
				return fmt.Errorf("failed to create link from %s to %s: %w", old, target, err)
			}
			continue // shares the owner and mode of the file it links to

		default:
			continue // devices and fifos aren't extracted
		}

		if err := os.Lchown(target, header.Uid, header.Gid); err != nil {
			return fmt.Errorf("failed to set owner of %s: %w", target, err)
		}
		// chmod after chown: chown clears setuid, and the umask trimmed the mode on create
		if header.Typeflag != tar.TypeSymlink {
			if err := os.Chmod(target, header.FileInfo().Mode()); err != nil {
				return fmt.Errorf("failed to set mode of %s: %w", target, err)
			}
		}
	}
	return nil
}

// safeJoin returns root/name, or an error if writing there could touch
// a file outside root: name is absolute or has "..", or one of its
// folders is a symlink, which could point anywhere on the host.
// extractLayer replaces a symlink at name itself before writing.
func safeJoin(root, name string) (string, error) {
	if !filepath.IsLocal(name) {
		return "", fmt.Errorf("layer path %q is outside the layer", name)
	}
	path := root
	for part := range strings.SplitSeq(filepath.Dir(filepath.Clean(name)), "/") {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if err != nil {
			break // missing parts are created later as real folders
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("layer path %q goes through symlink %s", name, path)
		}
	}
	return filepath.Join(root, name), nil
}

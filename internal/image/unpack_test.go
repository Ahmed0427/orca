package image

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

// layer builds a gzipped tar from headers; regular files get "data".
// Entries belong to the test's user, the only owner it can chown to.
func layer(t *testing.T, headers ...tar.Header) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, h := range headers {
		h.Uid, h.Gid = os.Getuid(), os.Getgid()
		if h.Typeflag == tar.TypeReg {
			h.Size = 4
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte("data")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestExtractLayerWritesFiles(t *testing.T) {
	dir := t.TempDir()
	l := layer(t,
		tar.Header{Name: "etc/", Typeflag: tar.TypeDir, Mode: 0755},
		tar.Header{Name: "etc/hostname", Typeflag: tar.TypeReg, Mode: 0644},
		tar.Header{Name: "usr/bin/tool", Typeflag: tar.TypeReg, Mode: 0755}, // parents not in the tar
	)
	if err := extractLayer(l, dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"etc/hostname", "usr/bin/tool"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != "data" {
			t.Errorf("%s = %q, %v; want \"data\"", name, b, err)
		}
	}
}

func TestExtractLayerStaysInside(t *testing.T) {
	tests := []struct {
		name    string
		headers func(outside string) []tar.Header
	}{
		{"dot-dot path", func(outside string) []tar.Header {
			return []tar.Header{{Name: "../../../../../.." + outside + "/evil", Typeflag: tar.TypeReg}}
		}},
		{"absolute path", func(outside string) []tar.Header {
			return []tar.Header{{Name: outside + "/evil", Typeflag: tar.TypeReg}}
		}},
		{"file through a symlink", func(outside string) []tar.Header {
			return []tar.Header{
				{Name: "link", Typeflag: tar.TypeSymlink, Linkname: outside},
				{Name: "link/evil", Typeflag: tar.TypeReg},
			}
		}},
		{"hard link to outside", func(outside string) []tar.Header {
			return []tar.Header{{Name: "evil", Typeflag: tar.TypeLink, Linkname: "../../../../../.." + outside + "/target"}}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outside := t.TempDir()
			if err := os.WriteFile(filepath.Join(outside, "target"), nil, 0644); err != nil {
				t.Fatal(err)
			}
			if err := extractLayer(layer(t, tt.headers(outside)...), t.TempDir()); err == nil {
				t.Error("extract succeeded, want an error")
			}
			if _, err := os.Lstat(filepath.Join(outside, "evil")); err == nil {
				t.Fatal("layer wrote outside its directory")
			}
		})
	}
}

func TestExtractLayerKeepsModes(t *testing.T) {
	dir := t.TempDir()
	l := layer(t,
		tar.Header{Name: "tmp/", Typeflag: tar.TypeDir, Mode: 01777},
		tar.Header{Name: "shared", Typeflag: tar.TypeReg, Mode: 0666},
	)
	if err := extractLayer(l, dir); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{
		"tmp":    os.ModeDir | os.ModeSticky | 0777,
		"shared": 0666,
	} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != want {
			t.Errorf("%s mode = %v, want %v", name, info.Mode(), want)
		}
	}
}

// A later entry replaces an earlier one with the same name. Replacing a
// symlink must not write through it.
func TestExtractLayerReplacesEntries(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.Chmod(outside, 0700); err != nil {
		t.Fatal(err)
	}
	l := layer(t,
		tar.Header{Name: "file", Typeflag: tar.TypeSymlink, Linkname: outside + "/evil"},
		tar.Header{Name: "file", Typeflag: tar.TypeReg, Mode: 0644},
		tar.Header{Name: "dir", Typeflag: tar.TypeSymlink, Linkname: outside},
		tar.Header{Name: "dir/", Typeflag: tar.TypeDir, Mode: 0777},
		tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "old"},
		tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "new"},
		tar.Header{Name: "hard", Typeflag: tar.TypeLink, Linkname: "link"}, // link(2) doesn't follow symlinks
	)
	if err := extractLayer(l, dir); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "file")); err != nil || string(b) != "data" {
		t.Errorf("file = %q, %v; want \"data\"", b, err)
	}
	if info, err := os.Lstat(filepath.Join(dir, "dir")); err != nil || !info.IsDir() {
		t.Errorf("dir is not a real folder: %v, %v", info, err)
	}
	for _, name := range []string{"link", "hard"} {
		if target, err := os.Readlink(filepath.Join(dir, name)); err != nil || target != "new" {
			t.Errorf("%s -> %q, %v; want -> new", name, target, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(outside, "evil")); err == nil {
		t.Error("replacing a symlink wrote through it")
	}
	if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0700 {
		t.Errorf("replacing a symlink changed the folder it pointed to: %v, %v", info, err)
	}
}

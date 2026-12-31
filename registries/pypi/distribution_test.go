package pypi

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func writeSdist(t *testing.T, path, name string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	// Setuptools also includes a nested egg-info copy. Only the top-level
	// PKG-INFO describes the distribution.
	for _, item := range []struct{ path, name string }{
		{"demo_pkg-1.0/demo_pkg.egg-info/PKG-INFO", "decoy"},
		{"demo_pkg-1.0/PKG-INFO", name},
	} {
		data := "Metadata-Version: 2.1\nName: " + item.name + "\nVersion: 1.0\n"
		if err := tw.WriteHeader(&tar.Header{Name: item.path, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, data); err != nil {
			t.Fatal(err)
		}
	}
	for _, closer := range []io.Closer{tw, gz, file} {
		if err := closer.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func writeZip(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(file)
	for path, data := range entries {
		entry, err := zw.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDistributionName(t *testing.T) {
	const meta = "demo-1.0.dist-info/METADATA"
	for _, tc := range []struct {
		name    string
		file    string
		entries map[string]string
		want    string
	}{
		{"zip sdist", "demo.zip", map[string]string{"demo-1.0/PKG-INFO": "Name: demo\n"}, "demo"},
		{"nested only", "demo.whl", map[string]string{"vendor/" + meta: "Name: demo\n"}, ""},
		{"missing name", "demo.whl", map[string]string{meta: "Version: 1.0\n\nName: demo\n"}, ""},
		{"invalid name", "demo.whl", map[string]string{meta: "Name: -demo\n"}, ""},
		{"two names", "demo.whl", map[string]string{meta: "Name: demo\nName: other\n"}, ""},
		{"two metadata files", "demo.whl", map[string]string{meta: "Name: demo\n", "other.dist-info/METADATA": "Name: other\n"}, ""},
		{"bad wheel", "demo.whl", nil, ""},
		{"bad source", "demo.tar.gz", nil, ""},
		{"unrecognized file", "demo.txt", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tc.file)
			if tc.entries != nil {
				writeZip(t, path, tc.entries)
			} else if err := os.WriteFile(path, []byte("not a distribution"), 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := distributionName(path); got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("distributionName() = %q, %v; want %q (empty means error)", got, err, tc.want)
			}
		})
	}
}

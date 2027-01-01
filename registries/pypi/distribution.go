package pypi

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	"net/mail"
	"os"
	"regexp"
	"strings"
)

var (
	validName  = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?$`)
	separators = regexp.MustCompile(`[-_.]+`)
)

// PyPI compares project names after case folding and collapsing separators (PEP 503).
func normalizedName(name string) string {
	return separators.ReplaceAllString(strings.ToLower(name), "-")
}

// Read the actual package metadata, not the distribution filename. A source
// archive may also contain a nested .egg-info/PKG-INFO from the build.
func distributionName(path string) (string, error) {
	if strings.HasSuffix(path, ".tar.gz") {
		return tarballName(path)
	}
	wheel := strings.HasSuffix(path, ".whl")
	if !wheel && !strings.HasSuffix(path, ".zip") {
		return "", fmt.Errorf("unsupported distribution type")
	}

	archive, err := zip.OpenReader(path)
	if err != nil {
		return "", err
	}
	defer archive.Close()

	var metadata *zip.File
	for _, f := range archive.File {
		if !isMetadata(f.Name, wheel) {
			continue
		}
		if metadata != nil || !f.Mode().IsRegular() {
			return "", fmt.Errorf("ambiguous or invalid package metadata")
		}
		metadata = f
	}
	if metadata == nil {
		return "", fmt.Errorf("missing package metadata")
	}
	r, err := metadata.Open()
	if err != nil {
		return "", err
	}
	defer r.Close()
	return metadataName(r)
}

func tarballName(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return "", err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	var name string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if !isMetadata(h.Name, false) {
			continue
		}
		if name != "" || h.Typeflag != tar.TypeReg {
			return "", fmt.Errorf("ambiguous or invalid package metadata")
		}
		name, err = metadataName(tr)
		if err != nil {
			return "", err
		}
	}
	if name == "" {
		return "", fmt.Errorf("missing package metadata")
	}
	return name, nil
}

func isMetadata(path string, wheel bool) bool {
	dir, file, ok := strings.Cut(path, "/")
	if !ok || dir == "" || dir == "." || dir == ".." {
		return false
	}
	if wheel {
		return strings.HasSuffix(dir, ".dist-info") && file == "METADATA"
	}
	return file == "PKG-INFO"
}

func metadataName(r io.Reader) (string, error) {
	// Setuptools can end PKG-INFO at the last header. Go 1.20's mail
	// reader expects a blank line between headers and the (optional) body.
	msg, err := mail.ReadMessage(io.MultiReader(r, strings.NewReader("\n\n")))
	if err != nil {
		return "", err
	}
	names := msg.Header["Name"]
	if len(names) != 1 || !validName.MatchString(names[0]) {
		return "", fmt.Errorf("expected a single valid Name header")
	}
	return names[0], nil
}

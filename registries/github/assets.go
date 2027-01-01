package github

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const checksumsName = "SHA256SUMS"

// GitHub renames uploaded files that use other characters, which would leave
// the checksums naming files that do not exist.
var validAssetName = regexp.MustCompile(`^[A-Za-z0-9_+-][A-Za-z0-9._+-]*$`)

// releaseFiles expands the patterns to absolute paths. If none of the files is
// a checksum list, it writes one into dir and adds it. Otherwise it verifies
// the list against the other files.
func releaseFiles(patterns []string, dir string) ([]string, error) {
	var files []string
	var lists []string
	seen := make(map[string]string)
	for _, pattern := range patterns {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return nil, fmt.Errorf("asset pattern %q: %w", pattern, err)
		}
		if len(matches) == 0 {
			return nil, fmt.Errorf("asset pattern %q matches no files", pattern)
		}
		for _, match := range matches {
			path, err := filepath.Abs(match)
			if err != nil {
				return nil, err
			}
			name := filepath.Base(path)
			if previous, ok := seen[name]; ok {
				if previous == path {
					continue
				}
				return nil, fmt.Errorf("two assets are named %q", name)
			}
			info, err := os.Stat(path)
			if err != nil {
				return nil, err
			}
			if !info.Mode().IsRegular() || info.Size() == 0 {
				return nil, fmt.Errorf("asset %q must be a non-empty file", match)
			}
			// gh reads text after "#" as a display label.
			if !validAssetName.MatchString(name) || strings.Contains(path, "#") {
				return nil, fmt.Errorf("asset %q: use only letters, digits, '.', '_', '+' and '-' in file names, and no '#' in the path", match)
			}
			seen[name] = path
			files = append(files, path)
			if name == checksumsName || name == checksumsName+".txt" {
				lists = append(lists, path)
			}
		}
	}

	sums := make(map[string]string)
	for _, path := range files {
		if name := filepath.Base(path); name != checksumsName && name != checksumsName+".txt" {
			sum, err := fileSum(path)
			if err != nil {
				return nil, err
			}
			sums[name] = sum
		}
	}

	switch len(lists) {
	case 0:
		var content strings.Builder
		for _, path := range files {
			fmt.Fprintf(&content, "%s  %s\n", sums[filepath.Base(path)], filepath.Base(path))
		}
		generated := filepath.Join(dir, checksumsName)
		if err := os.WriteFile(generated, []byte(content.String()), 0o644); err != nil {
			return nil, err
		}
		return append(files, generated), nil
	case 1:
		return files, verifySums(lists[0], sums)
	default:
		return nil, fmt.Errorf("provide only one checksum list")
	}
}

// verifySums requires the list to cover exactly the given files.
func verifySums(list string, sums map[string]string) error {
	data, err := os.ReadFile(list)
	if err != nil {
		return err
	}
	listed := make(map[string]bool)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 2 {
			return fmt.Errorf("%s: malformed line %q", filepath.Base(list), line)
		}
		// sha256sum marks binary mode with "*" and may record "./name".
		name := strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./")
		if sum, ok := sums[name]; !ok || !strings.EqualFold(sum, fields[0]) {
			return fmt.Errorf("%s: %q is not an asset or its checksum does not match", filepath.Base(list), name)
		}
		listed[name] = true
	}
	if len(listed) != len(sums) {
		return fmt.Errorf("%s does not list every asset", filepath.Base(list))
	}
	return nil
}

func fileSum(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

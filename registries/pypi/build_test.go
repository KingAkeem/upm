package pypi

import (
	"archive/zip"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/KingAkeem/upm/pkg/registry"
)

// Runs the real build, with Twine replaced, against a project whose build/
// still holds a module that has since been deleted.
func TestPublishWheelExcludesStaleBuildFiles(t *testing.T) {
	// The isolated build downloads the backend, so this also needs PyPI access.
	if out, err := exec.Command("python3", "-c", "import build.__main__").CombinedOutput(); err != nil {
		t.Skipf("python3 with the build package is required: %v\n%s", err, out)
	}

	for _, tc := range []struct{ name, config, pyproject string }{
		{name: "default build directory"},
		{name: "build directory set in setup.cfg", config: "[build]\nbuild_lib = build/lib\n[bdist_wheel]\nbdist_dir = build/bdist\n"},
		{name: "pyproject.toml with hatchling", pyproject: "[build-system]\nrequires = [\"hatchling\"]\nbuild-backend = \"hatchling.build\"\n[project]\nname = \"demo\"\nversion = \"1.0\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTempDir(t)
			t.Setenv("UPM_PYTHON", "python3")
			stale := []string{"build/lib/demo/deleted.py", "build/bdist/deleted.py"}
			files := map[string]string{
				"setup.py":         "from setuptools import setup\nsetup(name='demo', version='1.0', packages=['demo'])\n",
				"setup.cfg":        tc.config,
				"demo/__init__.py": "",
				stale[0]:           "old",
				stale[1]:           "old",
			}
			for path, data := range files {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			// Replace the setup.py project with a pyproject.toml one.
			if tc.pyproject != "" {
				if err := os.Remove("setup.py"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile("pyproject.toml", []byte(tc.pyproject), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// A local build.py must not replace the build module.
			if err := os.WriteFile("build.py", []byte("raise SystemExit(3)\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			var contents map[string]bool
			reg := &PypiRegistry{command: func(name string, args ...string) *exec.Cmd {
				if name != "twine" {
					return exec.Command(name, args...)
				}
				for _, path := range args[1:] {
					if filepath.Ext(path) != ".whl" {
						continue
					}
					wheel, err := zip.OpenReader(path)
					if err != nil {
						t.Fatal(err)
					}
					defer wheel.Close()
					contents = map[string]bool{}
					for _, f := range wheel.File {
						contents[f.Name] = true
					}
				}
				return pypiHelperCmd(t, false)
			}}
			if err := reg.Publish(registry.PublishOptions{Package: "demo"}); err != nil {
				t.Fatal(err)
			}
			if !contents["demo/__init__.py"] || contents["demo/deleted.py"] || contents["deleted.py"] {
				t.Errorf("unexpected wheel contents: %v", contents)
			}
			for _, path := range stale {
				if data, err := os.ReadFile(path); err != nil || string(data) != "old" {
					t.Errorf("user file %s changed: %q, %v", path, data, err)
				}
			}
		})
	}
}

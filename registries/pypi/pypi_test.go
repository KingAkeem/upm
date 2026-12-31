package pypi

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"upm/pkg/registry"
)

func TestInspectMapsVerifiedMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/pypi/fixture-package/json" {
			t.Fatalf("unexpected request path: %s", request.URL.Path)
		}
		response.Header().Set("Content-Type", "application/json")
		fmt.Fprint(response, `{
			"info":{
				"name":"fixture-package",
				"version":"1.4.0",
				"license":"Apache-2.0",
				"author":"Primary Author",
				"maintainer":"Package Maintainer",
				"package_url":"https://pypi.org/project/fixture-package/",
				"project_urls":{"Source":"https://github.com/example/fixture-package"}
			},
			"releases":{
				"1.3.0":[{"upload_time_iso_8601":"2025-01-02T03:04:05Z","yanked":false}],
				"1.4.0":[{"upload_time_iso_8601":"2026-02-03T04:05:06Z","yanked":true,"yanked_reason":"broken wheel"}]
			}
		}`)
	}))
	defer server.Close()

	value := NewPypiRegistry(map[string]interface{}{"url": server.URL, "client": server.Client()})
	inspection, err := value.Inspect("fixture-package", time.Date(2026, time.July, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if inspection.LatestVersion != "1.4.0" || inspection.License != "Apache-2.0" {
		t.Fatalf("unexpected metadata: %#v", inspection)
	}
	if inspection.RepositoryURL != "https://github.com/example/fixture-package" {
		t.Fatalf("unexpected repository URL: %q", inspection.RepositoryURL)
	}
	if inspection.Yanked == nil || !*inspection.Yanked {
		t.Fatal("expected yanked metadata")
	}
	if len(inspection.Warnings) != 1 || inspection.Warnings[0].Code != "yanked" {
		t.Fatalf("expected one inferred yanked warning, got %v", inspection.Warnings)
	}
}

func TestInspectDoesNotMarkMixedFilesYanked(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		fmt.Fprint(response, `{
			"info":{"name":"fixture-package","version":"1.0.0"},
			"releases":{"1.0.0":[
				{"upload_time_iso_8601":"2026-01-01T00:00:00Z","yanked":true},
				{"upload_time_iso_8601":"2026-01-01T00:00:01Z","yanked":false}
			]}
		}`)
	}))
	defer server.Close()

	value := NewPypiRegistry(map[string]interface{}{"url": server.URL, "client": server.Client()})
	inspection, err := value.Inspect("fixture-package", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Yanked == nil || *inspection.Yanked {
		t.Fatal("release should only be yanked when every current file is yanked")
	}
}

func TestFetchMapsPackageMetadataAndFallbacks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/pypi/demo-pkg/json" {
			t.Fatalf("unexpected request path: %s", request.URL.Path)
		}
		response.Header().Set("Content-Type", "application/json")
		fmt.Fprint(response, `{
			"info":{
				"name":"demo-pkg",
				"version":"2.3.4",
				"description":"A demo Python package",
				"author":"Alice",
				"maintainer":"Alice",
				"classifiers":["License :: OSI Approved :: MIT License"],
				"home_page":"https://example.com/demo-pkg"
			}
		}`)
	}))
	defer server.Close()

	reg := NewPypiRegistry(map[string]interface{}{"url": server.URL, "client": server.Client()})
	pkg, err := reg.Fetch("demo-pkg")
	if err != nil {
		t.Fatalf("Fetch returned unexpected error: %v", err)
	}
	if pkg.Type() != Type {
		t.Errorf("Type() = %q, want %q", pkg.Type(), Type)
	}
	if pkg.Name() != "demo-pkg" {
		t.Errorf("Name() = %q, want %q", pkg.Name(), "demo-pkg")
	}
	if pkg.Author() != "Alice" {
		t.Errorf("Author() = %q, want deduplicated %q", pkg.Author(), "Alice")
	}
	if pkg.Description() != "A demo Python package" {
		t.Errorf("Description() = %q, want %q", pkg.Description(), "A demo Python package")
	}
	if pkg.License() != "License :: OSI Approved :: MIT License" {
		t.Errorf("License() = %q, want classifier fallback", pkg.License())
	}
	if pkg.Version() != "2.3.4" {
		t.Errorf("Version() = %q, want %q", pkg.Version(), "2.3.4")
	}

	pypiPkg := pkg.(*Package)
	if got := pypiPkg.PackageURL(); got != "https://pypi.org/project/demo-pkg/" {
		t.Errorf("PackageURL() = %q, want fallback URL", got)
	}
	if got := pypiPkg.RepositoryURL(); got != "https://example.com/demo-pkg" {
		t.Errorf("RepositoryURL() = %q, want home_page fallback", got)
	}
	if got := pypiPkg.String(); got != "demo-pkg@2.3.4" {
		t.Errorf("String() = %q, want %q", got, "demo-pkg@2.3.4")
	}
}

func TestFetchErrorPaths(t *testing.T) {
	reg := NewPypiRegistry(map[string]interface{}{"url": "http://127.0.0.1:0"})
	if _, err := reg.Fetch("  "); err == nil || !strings.Contains(err.Error(), "name must be specified") {
		t.Fatalf("expected empty name error, got %v", err)
	}

	notFound := httptest.NewServer(http.NotFoundHandler())
	defer notFound.Close()
	regNotFound := NewPypiRegistry(map[string]interface{}{"url": notFound.URL, "client": notFound.Client()})
	_, err := regNotFound.Fetch("missing")
	var notFoundErr registry.PackageNotFoundError
	if !errors.As(err, &notFoundErr) || err.Error() != "package missing was not found in pypi" {
		t.Fatalf("expected PackageNotFoundError, got %v", err)
	}

	serverErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer serverErr.Close()
	regErr := NewPypiRegistry(map[string]interface{}{"url": serverErr.URL, "client": serverErr.Client()})
	if _, err := regErr.Fetch("pkg"); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("expected 502 error, got %v", err)
	}

	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "{invalid json")
	}))
	defer badJSON.Close()
	regJSON := NewPypiRegistry(map[string]interface{}{"url": badJSON.URL, "client": badJSON.Client()})
	if _, err := regJSON.Fetch("pkg"); err == nil {
		t.Fatal("expected JSON decode error, got nil")
	}
}

func TestPackageString(t *testing.T) {
	pkg := Package{
		Info: Info{
			Name:    "requests",
			Version: "2.31.0",
		},
	}
	if got := pkg.String(); got != "requests@2.31.0" {
		t.Errorf("String() = %q, want %q", got, "requests@2.31.0")
	}
	empty := Package{Info: Info{Name: "requests"}}
	if got := empty.String(); got != "requests@" {
		t.Errorf("String() = %q, want %q", got, "requests@")
	}
}

func withTempDir(t *testing.T) string {
	t.Helper()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(orig)
	})
	return dir
}

func TestPublishBuildsAndUploads(t *testing.T) {
	t.Run("default python3 and uploads built artifact", func(t *testing.T) {
		withTempDir(t)
		t.Setenv("UPM_PYTHON", "")

		var calls []string
		reg := &PypiRegistry{
			command: func(name string, arg ...string) *exec.Cmd {
				calls = append(calls, strings.Join(append([]string{name}, arg...), " "))
				createDist := "0"
				if len(calls) == 1 {
					createDist = "1"
				}
				return pypiHelperCmd(t, "0", createDist)
			},
		}

		if err := reg.Publish(registry.PublishOptions{Package: "demo-pkg"}); err != nil {
			t.Fatalf("Publish returned unexpected error: %v", err)
		}
		if len(calls) != 2 {
			t.Fatalf("expected 2 commands (build + upload), got %v", calls)
		}
		if calls[0] != "python3 setup.py sdist bdist_wheel" {
			t.Errorf("build command = %q, want %q", calls[0], "python3 setup.py sdist bdist_wheel")
		}
		wantUpload := "twine upload " + filepath.Join("dist", "pkg-1.0.0.tar.gz")
		if calls[1] != wantUpload {
			t.Errorf("upload command = %q, want %q", calls[1], wantUpload)
		}
	})

	t.Run("respects UPM_PYTHON override", func(t *testing.T) {
		withTempDir(t)
		t.Setenv("UPM_PYTHON", "custom-python")

		var calls []string
		reg := &PypiRegistry{
			command: func(name string, arg ...string) *exec.Cmd {
				calls = append(calls, strings.Join(append([]string{name}, arg...), " "))
				createDist := "0"
				if len(calls) == 1 {
					createDist = "1"
				}
				return pypiHelperCmd(t, "0", createDist)
			},
		}

		if err := reg.Publish(registry.PublishOptions{Package: "demo-pkg"}); err != nil {
			t.Fatalf("Publish returned unexpected error: %v", err)
		}
		if len(calls) == 0 || !strings.HasPrefix(calls[0], "custom-python setup.py sdist bdist_wheel") {
			t.Fatalf("expected UPM_PYTHON to be used, got %v", calls)
		}
	})

	t.Run("fails when dist directory is empty", func(t *testing.T) {
		withTempDir(t)
		calls := 0
		reg := &PypiRegistry{
			command: func(name string, arg ...string) *exec.Cmd {
				calls++
				return pypiHelperCmd(t, "0", "0")
			},
		}

		err := reg.Publish(registry.PublishOptions{Package: "demo-pkg"})
		if err == nil || !strings.Contains(err.Error(), "no distributions found under dist/") {
			t.Fatalf("expected missing dist error, got %v", err)
		}
		if calls != 1 {
			t.Fatalf("expected upload not to run when dist is empty, got %d calls", calls)
		}
	})

	t.Run("propagates build failure", func(t *testing.T) {
		withTempDir(t)
		calls := 0
		reg := &PypiRegistry{
			command: func(name string, arg ...string) *exec.Cmd {
				calls++
				return pypiHelperCmd(t, "1", "0")
			},
		}

		err := reg.Publish(registry.PublishOptions{Package: "demo-pkg"})
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("expected *exec.ExitError, got %T: %v", err, err)
		}
		if calls != 1 {
			t.Fatalf("expected only build command to run, got %d calls", calls)
		}
	})

	t.Run("propagates upload failure", func(t *testing.T) {
		withTempDir(t)
		calls := 0
		reg := &PypiRegistry{
			command: func(name string, arg ...string) *exec.Cmd {
				calls++
				if calls == 1 {
					return pypiHelperCmd(t, "0", "1")
				}
				return pypiHelperCmd(t, "1", "0")
			},
		}

		err := reg.Publish(registry.PublishOptions{Package: "demo-pkg"})
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("expected *exec.ExitError, got %T: %v", err, err)
		}
		if calls != 2 {
			t.Fatalf("expected build and upload commands to run, got %d calls", calls)
		}
	})
}

func pypiHelperCmd(t *testing.T, exitCode, createDist string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=TestPypiPublishHelperProcess", "--")
	cmd.Env = append(os.Environ(),
		"GO_WANT_HELPER_PROCESS=1",
		"HELPER_EXIT_CODE="+exitCode,
		"HELPER_CREATE_DIST="+createDist,
	)
	return cmd
}

func TestPypiPublishHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	if os.Getenv("HELPER_CREATE_DIST") == "1" {
		if err := os.MkdirAll("dist", 0o755); err != nil {
			os.Exit(2)
		}
		if err := os.WriteFile(filepath.Join("dist", "pkg-1.0.0.tar.gz"), []byte("fixture"), 0o644); err != nil {
			os.Exit(2)
		}
	}
	if os.Getenv("HELPER_EXIT_CODE") != "0" {
		os.Exit(1)
	}
	os.Exit(0)
}

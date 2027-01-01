package pypi

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/KingAkeem/upm/pkg/registry"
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

func TestPublishRejectsInvalidProjectNameBeforeBuild(t *testing.T) {
	reg := &PypiRegistry{command: func(name string, args ...string) *exec.Cmd {
		t.Fatal("must not build with an invalid project name")
		return nil
	}}
	if err := reg.Publish(registry.PublishOptions{Package: "bad/name"}); err == nil || !strings.Contains(err.Error(), "invalid PyPI package name") {
		t.Fatalf("expected invalid project name error, got %v", err)
	}
}

func TestPublishBuildsAndUploads(t *testing.T) {
	for _, tc := range []struct {
		name       string
		python     string
		sdistName  string
		wheelName  string
		failBuild  bool
		failCheck  bool
		failUpload bool
		checkOnly  bool
		wantErr    string
	}{
		{name: "only fresh distributions", sdistName: "Demo.Pkg", wheelName: "demo_pkg"},
		{name: "respects UPM_PYTHON", python: "custom-python", wheelName: "demo_pkg"},
		{name: "empty build with stale dist", wantErr: "no distributions"},
		{name: "wrong sdist", sdistName: "other", wheelName: "demo-pkg", wantErr: "does not match"},
		{name: "wrong wheel", sdistName: "demo-pkg", wheelName: "other", wantErr: "does not match"},
		{name: "invalid wheel metadata", sdistName: "demo-pkg", wheelName: "-bad", wantErr: "valid Name"},
		{name: "build failure", failBuild: true, sdistName: "demo-pkg"},
		{name: "check failure", wheelName: "demo_pkg", failCheck: true},
		{name: "check only", checkOnly: true, wheelName: "demo_pkg"},
		{name: "check only failure", checkOnly: true, wheelName: "demo_pkg", failCheck: true},
		{name: "upload failure", wheelName: "demo_pkg", failUpload: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTempDir(t)
			t.Setenv("UPM_PYTHON", tc.python)
			if err := os.Mkdir("dist", 0o755); err != nil {
				t.Fatal(err)
			}
			const stale = "dist/demo_pkg-0.1.tar.gz"
			if err := os.WriteFile(stale, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}

			var dir string
			var upload *exec.Cmd
			checked := false
			reg := &PypiRegistry{command: func(name string, args ...string) *exec.Cmd {
				if dir == "" {
					python := tc.python
					if python == "" {
						python = "python3"
					}
					if name != python || len(args) != 5 {
						t.Fatalf("unexpected build command: %s %q", name, args)
					}
					dir = args[3]
					project, err := os.Getwd()
					if err != nil {
						t.Fatal(err)
					}
					want := []string{"-m", "build", "--outdir", dir, project}
					if !reflect.DeepEqual(args, want) {
						t.Fatalf("build args = %q, want %q", args, want)
					}
					if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
						t.Fatalf("expected a fresh build directory, got %v, %v", files, err)
					}
					build := pypiHelperCmd(t, tc.failBuild)
					build.Env = append(build.Env, "HELPER_DIST="+dir, "HELPER_SDIST="+tc.sdistName, "HELPER_WHEEL="+tc.wheelName)
					return build
				}

				if upload != nil || name != "twine" || tc.wantErr != "" || tc.failBuild {
					t.Fatalf("unexpected upload: %s %q", name, args)
				}
				verb := "upload"
				if !checked {
					verb = "check"
				}
				want := []string{verb, filepath.Join(dir, "demo_pkg-1.0-py3-none-any.whl")}
				if tc.sdistName != "" {
					want = append(want, filepath.Join(dir, "demo_pkg-1.0.tar.gz"))
				}
				if !reflect.DeepEqual(args, want) {
					t.Fatalf("twine args = %q, want %q", args, want)
				}
				if !checked {
					checked = true
					check := pypiHelperCmd(t, tc.failCheck)
					check.Env = append(check.Env, "HELPER_DIST=")
					return check
				}
				if tc.failCheck || tc.checkOnly {
					t.Fatal("must not upload after a failed check or in check mode")
				}
				upload = pypiHelperCmd(t, tc.failUpload)
				upload.Env = append(upload.Env, "HELPER_DIST=")
				return upload
			}}

			err := reg.Publish(registry.PublishOptions{Package: "demo-pkg", Check: tc.checkOnly})
			var exitErr *exec.ExitError
			switch {
			case tc.failBuild || tc.failCheck || tc.failUpload:
				if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
					t.Fatalf("expected child exit status 1, got %v", err)
				}
			case tc.wantErr != "":
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected %q, got %v", tc.wantErr, err)
				}
			case err != nil:
				t.Fatal(err)
			}
			if tc.checkOnly && (!checked || upload != nil) {
				t.Fatal("check mode must run twine check and nothing after it")
			}
			if !tc.checkOnly && !tc.failBuild && !tc.failCheck && tc.wantErr == "" && (upload == nil || upload.Stdin != os.Stdin) {
				t.Fatal("twine upload must run with inherited stdin")
			}
			if _, err := os.Stat(filepath.Dir(dir)); dir == "" || !os.IsNotExist(err) {
				t.Errorf("build directory %q was not cleaned up: %v", dir, err)
			}
			if data, err := os.ReadFile(stale); err != nil || string(data) != "old" {
				t.Errorf("stale distribution changed: %q, %v", data, err)
			}
		})
	}
}

func pypiHelperCmd(t *testing.T, fail bool) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestPypiPublishHelperProcess$", "--")
	cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1", fmt.Sprintf("HELPER_FAIL=%t", fail))
	return cmd
}

func TestPypiPublishHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	if dir := os.Getenv("HELPER_DIST"); dir != "" {
		if name := os.Getenv("HELPER_SDIST"); name != "" {
			writeSdist(t, filepath.Join(dir, "demo_pkg-1.0.tar.gz"), name)
		}
		if name := os.Getenv("HELPER_WHEEL"); name != "" {
			writeZip(t, filepath.Join(dir, "demo_pkg-1.0-py3-none-any.whl"), map[string]string{
				"demo_pkg-1.0.dist-info/METADATA": "Metadata-Version: 2.1\r\nName: " + name + "\r\nVersion: 1.0\r\n\r\n",
			})
		}
	}
	if marker := os.Getenv("HELPER_BLOCK"); marker != "" {
		blockUntilSignalled(t, marker)
	}
	if os.Getenv("HELPER_FAIL") == "true" {
		os.Exit(1)
	}
	os.Exit(0)
}

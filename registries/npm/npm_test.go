package npm

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/KingAkeem/upm/pkg/registry"
)

func TestInspectMapsVerifiedMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/fixture-package" {
			t.Fatalf("unexpected request path: %s", request.URL.Path)
		}
		response.Header().Set("Content-Type", "application/json")
		fmt.Fprint(response, `{
			"name":"fixture-package",
			"license":"MIT",
			"author":{"name":"Primary Author"},
			"maintainers":[{"name":"Package Maintainer"}],
			"repository":{"type":"git","url":"git+https://github.com/example/fixture-package.git"},
			"dist-tags":{"latest":"2.0.0"},
			"versions":{"2.0.0":{"name":"fixture-package","version":"2.0.0","deprecated":"use the replacement"}},
			"time":{"2.0.0":"2026-01-02T03:04:05Z","modified":"2026-02-03T04:05:06Z"}
		}`)
	}))
	defer server.Close()

	value := NewNpmRegistry(map[string]interface{}{"url": server.URL, "client": server.Client()})
	inspection, err := value.Inspect("fixture-package", time.Date(2026, time.July, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if inspection.LatestVersion != "2.0.0" || inspection.License != "MIT" {
		t.Fatalf("unexpected metadata: %#v", inspection)
	}
	if inspection.RepositoryURL != "https://github.com/example/fixture-package" {
		t.Fatalf("unexpected repository URL: %q", inspection.RepositoryURL)
	}
	if inspection.Deprecated == nil || !*inspection.Deprecated {
		t.Fatal("expected deprecated metadata")
	}
	if len(inspection.Maintainers) != 2 {
		t.Fatalf("expected author and maintainer, got %v", inspection.Maintainers)
	}
	if len(inspection.Warnings) != 1 || inspection.Warnings[0].Code != "deprecated" {
		t.Fatalf("expected one inferred deprecation warning, got %v", inspection.Warnings)
	}
}

func TestFetchMapsPackageMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/fixture-package" {
			t.Fatalf("unexpected request path: %s", request.URL.Path)
		}
		response.Header().Set("Content-Type", "application/json")
		fmt.Fprint(response, `{
			"name":"fixture-package",
			"description":"A fixture npm package",
			"author":"Jane Doe <jane@example.com>",
			"license":{"type":"BSD-3-Clause"},
			"maintainers":[{"name":"Jane Doe"},{"email":"ops@example.com"}],
			"repository":"git://github.com/example/fixture-package.git",
			"dist-tags":{"latest":"1.2.3"},
			"versions":{"1.2.3":{"name":"fixture-package","version":"1.2.3","license":"MIT"}}
		}`)
	}))
	defer server.Close()

	reg := NewNpmRegistry(map[string]interface{}{"url": server.URL, "client": server.Client()})
	pkg, err := reg.Fetch("fixture-package")
	if err != nil {
		t.Fatalf("Fetch returned unexpected error: %v", err)
	}
	if pkg.Type() != Type {
		t.Errorf("Type() = %q, want %q", pkg.Type(), Type)
	}
	if pkg.Name() != "fixture-package" {
		t.Errorf("Name() = %q, want %q", pkg.Name(), "fixture-package")
	}
	if pkg.Author() != "Jane Doe" {
		t.Errorf("Author() = %q, want %q", pkg.Author(), "Jane Doe")
	}
	if pkg.Description() != "A fixture npm package" {
		t.Errorf("Description() = %q, want %q", pkg.Description(), "A fixture npm package")
	}
	if pkg.License() != "BSD-3-Clause" {
		t.Errorf("License() = %q, want %q", pkg.License(), "BSD-3-Clause")
	}
	if pkg.Version() != "1.2.3" {
		t.Errorf("Version() = %q, want %q", pkg.Version(), "1.2.3")
	}

	npmPkg := pkg.(*Package)
	if got := npmPkg.RepositoryURL(); got != "https://github.com/example/fixture-package" {
		t.Errorf("RepositoryURL() = %q, want %q", got, "https://github.com/example/fixture-package")
	}
	if got := npmPkg.String(); got != "fixture-package@1.2.3" {
		t.Errorf("String() = %q, want %q", got, "fixture-package@1.2.3")
	}
}

func TestFetchFallbacksAndRepositoryNormalization(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("Content-Type", "application/json")
		fmt.Fprint(response, `{
			"name":"fallback-pkg",
			"maintainers":[{"name":"Maintainer One"},{"email":"two@example.com"}],
			"repository":{"url":"git@github.com:example/fallback-pkg.git"},
			"versions":{"0.5.0":{"name":"fallback-pkg","version":"0.5.0","license":"ISC"}}
		}`)
	}))
	defer server.Close()

	reg := NewNpmRegistry(map[string]interface{}{"url": server.URL, "client": server.Client()})
	pkg, err := reg.Fetch("fallback-pkg")
	if err != nil {
		t.Fatalf("Fetch returned unexpected error: %v", err)
	}
	if pkg.Author() != "Maintainer One, two@example.com" {
		t.Errorf("Author() = %q, want %q", pkg.Author(), "Maintainer One, two@example.com")
	}
	if pkg.License() != "ISC" {
		t.Errorf("License() = %q, want %q", pkg.License(), "ISC")
	}
	if pkg.Version() != "0.5.0" {
		t.Errorf("Version() = %q, want %q", pkg.Version(), "0.5.0")
	}
	npmPkg := pkg.(*Package)
	if got := npmPkg.RepositoryURL(); got != "https://github.com/example/fallback-pkg" {
		t.Errorf("RepositoryURL() = %q, want %q", got, "https://github.com/example/fallback-pkg")
	}
}

func TestFetchReturnsContextualNotFound(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()

	value := NewNpmRegistry(map[string]interface{}{"url": server.URL, "client": server.Client()})
	_, err := value.Fetch("missing")
	if err == nil || err.Error() != "package missing was not found in npm" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestFetchErrorPaths(t *testing.T) {
	reg := NewNpmRegistry(map[string]interface{}{"url": "http://127.0.0.1:0"})
	if _, err := reg.Fetch("   "); err == nil || !strings.Contains(err.Error(), "name must be specified") {
		t.Fatalf("expected empty name error, got %v", err)
	}

	serverErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer serverErr.Close()
	regErr := NewNpmRegistry(map[string]interface{}{"url": serverErr.URL, "client": serverErr.Client()})
	if _, err := regErr.Fetch("pkg"); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("expected 500 error, got %v", err)
	}

	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "{invalid json")
	}))
	defer badJSON.Close()
	regJSON := NewNpmRegistry(map[string]interface{}{"url": badJSON.URL, "client": badJSON.Client()})
	if _, err := regJSON.Fetch("pkg"); err == nil {
		t.Fatal("expected JSON decode error, got nil")
	}
}

func TestPackageString(t *testing.T) {
	cases := []struct {
		name string
		pkg  Package
		want string
	}{
		{
			name: "uses dist-tags latest",
			pkg: Package{
				PackageName: "demo",
				DistTags: struct {
					Latest string `json:"latest"`
				}{Latest: "2.1.0"},
				Versions: map[string]Version{"1.0.0": {Version: "1.0.0"}},
			},
			want: "demo@2.1.0",
		},
		{
			name: "falls back to versions map",
			pkg: Package{
				PackageName: "demo",
				Versions:    map[string]Version{"0.9.0": {Version: "0.9.0"}},
			},
			want: "demo@0.9.0",
		},
		{
			name: "empty version",
			pkg:  Package{PackageName: "demo"},
			want: "demo@",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.pkg.String(); got != tc.want {
				t.Errorf("String() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPublishChecksPackageNameBeforeRunningNpm(t *testing.T) {
	for _, tc := range []struct {
		name string
		json string
		want string
	}{
		{"missing file", "", "package.json"},
		{"invalid JSON", "{", "package.json"},
		{"missing name", `{"version":"1.0.0"}`, "name"},
		{"empty name", `{"name":""}`, "name"},
		{"non-string", `{"name":42}`, "name"},
		{"different scope", `{"name":"@other/demo"}`, "does not match"},
		{"different scope with BOM", "\ufeff" + `{"name":"@other/demo"}`, "does not match"},
		{"wrong case", `{"name":"@org/Demo"}`, "does not match"},
		{"different field", `{"name":"wrong","Name":"@org/demo"}`, "does not match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withPackageJSON(t, tc.json)
			reg := &NpmRegistry{command: func(name string, arg ...string) *exec.Cmd {
				t.Fatal("must not invoke npm for an unverified package")
				return nil
			}}
			err := reg.Publish(registry.PublishOptions{Package: "@org/demo"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}

func withPackageJSON(t *testing.T, contents string) {
	t.Helper()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(orig); err != nil {
			t.Error(err)
		}
	})
	if contents != "" {
		if err := os.WriteFile("package.json", []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPublishWithUTF8BOM(t *testing.T) {
	withPackageJSON(t, "\ufeff"+`{"name":"@org/demo"}`)
	var called bool
	reg := &NpmRegistry{command: func(name string, arg ...string) *exec.Cmd {
		called = true
		return npmHelperCmd(t, "0")
	}}
	if err := reg.Publish(registry.PublishOptions{Package: "@org/demo"}); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("expected npm to run for a matching package with a BOM")
	}
}

func TestPublishSuccessAndFailure(t *testing.T) {
	withPackageJSON(t, `{"name":"@org/demo"}`)
	t.Run("success", func(t *testing.T) {
		var captured []string
		var cmd *exec.Cmd
		reg := &NpmRegistry{
			command: func(name string, arg ...string) *exec.Cmd {
				captured = append([]string{name}, arg...)
				cmd = npmHelperCmd(t, "0")
				return cmd
			},
		}
		if err := reg.Publish(registry.PublishOptions{Package: "@org/demo"}); err != nil {
			t.Fatalf("Publish returned unexpected error: %v", err)
		}
		if cmd == nil || cmd.Stdin != os.Stdin {
			t.Fatal("npm publish must inherit stdin")
		}
		if strings.Join(captured, " ") != "npm publish" {
			t.Fatalf("command = %v, want [npm publish]", captured)
		}
	})

	t.Run("check only", func(t *testing.T) {
		var captured []string
		reg := &NpmRegistry{command: func(name string, arg ...string) *exec.Cmd {
			captured = append([]string{name}, arg...)
			return npmHelperCmd(t, "0")
		}}
		if err := reg.Publish(registry.PublishOptions{Package: "@org/demo", Check: true}); err != nil {
			t.Fatalf("Publish returned unexpected error: %v", err)
		}
		if strings.Join(captured, " ") != "npm publish --dry-run" {
			t.Fatalf("command = %v, want [npm publish --dry-run]", captured)
		}
	})

	t.Run("non-zero exit", func(t *testing.T) {
		reg := &NpmRegistry{
			command: func(name string, arg ...string) *exec.Cmd {
				return npmHelperCmd(t, "1")
			},
		}
		err := reg.Publish(registry.PublishOptions{Package: "@org/demo"})
		if err == nil {
			t.Fatal("expected error from failing publish command, got nil")
		}
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("expected *exec.ExitError, got %T: %v", err, err)
		}
	})
}

func npmHelperCmd(t *testing.T, exitCode string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=TestNpmPublishHelperProcess", "--")
	cmd.Env = append(os.Environ(),
		"GO_WANT_HELPER_PROCESS=1",
		"HELPER_EXIT_CODE="+exitCode,
	)
	return cmd
}

func TestNpmPublishHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	if os.Getenv("HELPER_EXIT_CODE") != "0" {
		os.Exit(1)
	}
	os.Exit(0)
}

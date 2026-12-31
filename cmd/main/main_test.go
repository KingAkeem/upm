package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
	"upm/pkg/registry"
)

type fakePackage struct {
	regType     string
	name        string
	author      string
	description string
	license     string
	version     string
}

func (p fakePackage) Type() string        { return p.regType }
func (p fakePackage) Name() string        { return p.name }
func (p fakePackage) Author() string      { return p.author }
func (p fakePackage) Description() string { return p.description }
func (p fakePackage) License() string     { return p.license }
func (p fakePackage) Version() string     { return p.version }

type fakeRegistry struct {
	regType   string
	fetchFn   func(name string) (registry.Package, error)
	inspectFn func(name string, now time.Time) (registry.Inspection, error)
	publishFn func(options registry.PublishOptions) error
}

func (f fakeRegistry) Type() string                                { return f.regType }
func (f fakeRegistry) Fetch(name string) (registry.Package, error) { return f.fetchFn(name) }
func (f fakeRegistry) Inspect(name string, now time.Time) (registry.Inspection, error) {
	return f.inspectFn(name, now)
}
func (f fakeRegistry) Publish(options registry.PublishOptions) error { return f.publishFn(options) }

func registerFakeRegistry(t *testing.T, reg fakeRegistry) string {
	t.Helper()
	name := "fake-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	reg.regType = name
	registry.Register(name, func(settings map[string]interface{}) registry.Registry {
		return reg
	})
	origAvailable := availableRegistries
	availableRegistries = []string{name}
	t.Cleanup(func() {
		availableRegistries = origAvailable
	})
	return name
}

func TestPublishDefaultsToSafePreview(t *testing.T) {
	t.Setenv("NPM_USERNAME", "fixture-account")
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	code := run([]string{"publish", "-n", "example-package", "-r", "npm"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected success, got %d: %s", code, stderr.String())
	}
	output := stdout.String()
	for _, expected := range []string{
		"dry-run (no commands executed)",
		"Registry: npm",
		"Account: fixture-account",
		"Package: example-package",
	} {
		if !strings.Contains(output, expected) {
			t.Errorf("expected %q in output:\n%s", expected, output)
		}
	}
}

func TestPlaintextPasswordFlagIsRejected(t *testing.T) {
	const credential = "do-not-echo-this-value"
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	code := run([]string{"publish", "-n", "example-package", "-r", "pypi", "-p", credential}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("expected usage failure, got %d", code)
	}
	if strings.Contains(stdout.String()+stderr.String(), credential) {
		t.Fatal("secret was written to command output")
	}
}

func TestExecuteRequiresOneExplicitRegistry(t *testing.T) {
	_, err := parseOptions([]string{"publish", "-n", "example-package", "-r", "npm,pypi", "--execute"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "exactly one registry") {
		t.Fatalf("expected explicit single-registry error, got %v", err)
	}
}

func TestParseOptionsAndRegistries(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "action is required: fetch, inspect, or publish"},
		{[]string{"bogus", "-n", "pkg"}, `unsupported action "bogus"`},
		{[]string{"fetch"}, "package name is required; use -n or --name"},
		{[]string{"publish", "-n", "pkg"}, "publish requires an explicit registry with -r or --registries"},
		{[]string{"publish", "-n", "pkg", "-r", "npm", "--dry-run", "--execute"}, "--dry-run and --execute cannot be combined"},
	} {
		if _, err := parseOptions(tc.args, &bytes.Buffer{}); err == nil || err.Error() != tc.want {
			t.Errorf("parseOptions(%q) error = %v, want %q", tc.args, err, tc.want)
		}
	}

	got, err := parseRegistries("npm, npm, pypi")
	if err != nil {
		t.Fatalf("parseRegistries returned unexpected error: %v", err)
	}
	if strings.Join(got, ",") != "npm,pypi" {
		t.Fatalf("parseRegistries = %v, want [npm pypi]", got)
	}
	if _, err := parseRegistries("crates"); err == nil || err.Error() != `unsupported registry "crates"` {
		t.Fatalf("expected unsupported registry error for crates, got %v", err)
	}
}

func TestRunFetch(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		regName := registerFakeRegistry(t, fakeRegistry{
			fetchFn: func(name string) (registry.Package, error) {
				return fakePackage{
					regType:     "fake",
					name:        name,
					author:      "Author Name",
					description: "Short description",
					license:     "MIT",
					version:     "1.0.0",
				}, nil
			},
		})
		var stdout, stderr bytes.Buffer
		code := run([]string{"fetch", "-n", "demo", "-r", regName}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("expected 0, got %d: %s", code, stderr.String())
		}
		for _, want := range []string{"Name: demo", "Author: Author Name", "License: MIT", "Version: 1.0.0"} {
			if !strings.Contains(stdout.String(), want) {
				t.Errorf("missing %q in stdout:\n%s", want, stdout.String())
			}
		}
	})

	t.Run("not found", func(t *testing.T) {
		regName := registerFakeRegistry(t, fakeRegistry{
			fetchFn: func(name string) (registry.Package, error) {
				return nil, registry.NewPackageNotFoundError(name, "fake")
			},
		})
		var stdout, stderr bytes.Buffer
		code := run([]string{"fetch", "-n", "missing", "-r", regName}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("expected 1, got %d", code)
		}
		if want := "Error: missing was not found in " + regName + "\n"; stderr.String() != want {
			t.Fatalf("stderr = %q, want %q", stderr.String(), want)
		}
	})

	t.Run("generic error", func(t *testing.T) {
		regName := registerFakeRegistry(t, fakeRegistry{
			fetchFn: func(name string) (registry.Package, error) {
				return nil, errors.New("network failure")
			},
		})
		var stdout, stderr bytes.Buffer
		code := run([]string{"fetch", "-n", "demo", "-r", regName}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("expected 1, got %d", code)
		}
		if !strings.Contains(stderr.String(), "network failure") {
			t.Fatalf("unexpected stderr: %s", stderr.String())
		}
	})
}

func TestRunInspect(t *testing.T) {
	now := time.Date(2026, time.June, 1, 0, 0, 0, 0, time.UTC)
	deprecated := false
	regName := registerFakeRegistry(t, fakeRegistry{
		inspectFn: func(name string, _ time.Time) (registry.Inspection, error) {
			return registry.Inspection{
				Registry:      "fake",
				Name:          name,
				LatestVersion: "3.0.0",
				License:       "MIT",
				Maintainers:   []string{"Alice"},
				UpdatedAt:     &now,
				Deprecated:    &deprecated,
				PackageURL:    "https://example.com/pkg",
				RepositoryURL: "https://github.com/example/pkg",
			}, nil
		},
	})
	var stdout, stderr bytes.Buffer
	code := run([]string{"inspect", "-n", "demo", "-r", regName}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected 0, got %d: %s", code, stderr.String())
	}
	for _, want := range []string{"Verified registry metadata:", "Latest version: 3.0.0", "Deprecated: false", "None."} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("missing %q in stdout:\n%s", want, stdout.String())
		}
	}
}

func TestRunPublishExecute(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		var gotOpts registry.PublishOptions
		regName := registerFakeRegistry(t, fakeRegistry{
			publishFn: func(options registry.PublishOptions) error {
				gotOpts = options
				return nil
			},
		})
		var stdout, stderr bytes.Buffer
		code := run([]string{"publish", "-n", "demo", "-r", regName, "--account", "release-bot", "--execute"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("expected 0, got %d: %s", code, stderr.String())
		}
		if gotOpts.Package != "demo" || gotOpts.Account != "release-bot" {
			t.Fatalf("unexpected publish options: %#v", gotOpts)
		}
		if !strings.Contains(stdout.String(), "Mode: execute") {
			t.Errorf("expected execute mode in stdout:\n%s", stdout.String())
		}
	})

	t.Run("error", func(t *testing.T) {
		regName := registerFakeRegistry(t, fakeRegistry{
			publishFn: func(options registry.PublishOptions) error {
				return errors.New("upload rejected")
			},
		})
		var stdout, stderr bytes.Buffer
		code := run([]string{"publish", "-n", "demo", "-r", regName, "--execute"}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("expected 1, got %d", code)
		}
		if !strings.Contains(stderr.String(), "upload rejected") {
			t.Fatalf("unexpected stderr: %s", stderr.String())
		}
	})
}

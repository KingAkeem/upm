package pypi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"upm/pkg/registry"
)

var Type string = "pypi"

type PypiRegistry struct {
	URL     string
	Client  *http.Client
	command func(name string, arg ...string) *exec.Cmd
}

func init() {
	registry.Register(Type, NewPypiRegistry)
}

func (p *PypiRegistry) Publish(options registry.PublishOptions) error {
	if !validName.MatchString(options.Package) {
		return fmt.Errorf("invalid PyPI package name %q", options.Package)
	}
	cmdFunc := p.command
	if cmdFunc == nil {
		cmdFunc = exec.Command
	}
	python := strings.TrimSpace(os.Getenv("UPM_PYTHON"))
	if python == "" {
		python = "python3"
	}

	// Catch interrupts before creating anything, so that Ctrl-C returns through
	// the deferred cleanup instead of killing UPM.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupts)

	root, err := os.MkdirTemp("", "upm-dist-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	// Both setuptools commands have their own output option. Never read or
	// clear the user's dist/ directory, even when this build produces nothing.
	dir := filepath.Join(root, "dist")
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}

	// Setuptools reuses build/, which can still hold deleted modules, and would
	// put them in the wheel. Build elsewhere and leave the user's build/ alone.
	// Every path is set so that setup.cfg cannot point back into the project.
	work := filepath.Join(root, "build")
	lib := filepath.Join(work, "lib")
	buildCmd := cmdFunc(python, "setup.py",
		"sdist", "--dist-dir", dir,
		"build", "--build-base", work,
		"--build-lib", lib, "--build-purelib", lib, "--build-platlib", lib,
		"--build-temp", filepath.Join(work, "temp"),
		"--build-scripts", filepath.Join(work, "scripts"),
		"bdist_wheel", "--bdist-dir", filepath.Join(work, "bdist"), "--dist-dir", dir)
	buildCmd.Stdout = os.Stdout
	buildCmd.Stderr = os.Stderr
	if err := runInterruptible(buildCmd, interrupts); err != nil {
		return err
	}
	fmt.Println("Success: Python package successfully built.")

	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no distributions found in the current build")
	}
	want := normalizedName(options.Package)
	distributions := make([]string, 0, len(files))
	for _, file := range files {
		if !file.Type().IsRegular() {
			return fmt.Errorf("expected a distribution file: %s", file.Name())
		}
		path := filepath.Join(dir, file.Name())
		name, err := distributionName(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", file.Name(), err)
		}
		if normalizedName(name) != want {
			return fmt.Errorf("%s: name %q does not match requested package %q", file.Name(), name, options.Package)
		}
		distributions = append(distributions, path)
	}

	uploadCmd := cmdFunc("twine", append([]string{"upload"}, distributions...)...)
	uploadCmd.Stdin = os.Stdin
	uploadCmd.Stdout = os.Stdout
	uploadCmd.Stderr = os.Stderr
	if err := runInterruptible(uploadCmd, interrupts); err != nil {
		return err
	}
	fmt.Printf("Success: Python package successfully uploaded to %s.\n", Type)
	return nil
}

func (p *PypiRegistry) Fetch(name string) (registry.Package, error) {
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("name must be specified")
	}

	uri, err := url.JoinPath(p.URL, "pypi", name, "json")
	if err != nil {
		return nil, err
	}

	resp, err := p.Client.Get(uri)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, registry.NewPackageNotFoundError(name, Type)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("pypi registry returned %s", resp.Status)
	}

	item := new(Package)
	err = json.NewDecoder(resp.Body).Decode(&item)
	if err != nil {
		return nil, err
	}

	return item, nil
}

func (p *PypiRegistry) Inspect(name string, now time.Time) (registry.Inspection, error) {
	value, err := p.Fetch(name)
	if err != nil {
		return registry.Inspection{}, err
	}
	item := value.(*Package)
	latestFiles := item.Releases[item.Version()]
	yanked := len(latestFiles) > 0
	var publishedAt *time.Time
	for _, file := range latestFiles {
		if !file.Yanked {
			yanked = false
		}
		if !file.UploadTime.IsZero() && (publishedAt == nil || file.UploadTime.Before(*publishedAt)) {
			value := file.UploadTime
			publishedAt = &value
		}
	}
	var updatedAt *time.Time
	for _, files := range item.Releases {
		for _, file := range files {
			if !file.UploadTime.IsZero() && (updatedAt == nil || file.UploadTime.After(*updatedAt)) {
				value := file.UploadTime
				updatedAt = &value
			}
		}
	}
	inspection := registry.Inspection{
		Registry:      Type,
		Name:          item.Name(),
		LatestVersion: item.Version(),
		License:       item.License(),
		Maintainers:   item.MaintainerNames(),
		PublishedAt:   publishedAt,
		UpdatedAt:     updatedAt,
		Yanked:        &yanked,
		PackageURL:    item.PackageURL(),
		RepositoryURL: item.RepositoryURL(),
	}
	inspection.InferWarnings(now)
	return inspection, nil
}

func (p *PypiRegistry) Type() string {
	return Type
}

func NewPypiRegistry(settings map[string]interface{}) registry.Registry {
	value := &PypiRegistry{URL: "https://pypi.org", Client: http.DefaultClient}
	if configuredURL, ok := settings["url"].(string); ok && configuredURL != "" {
		value.URL = configuredURL
	}
	if client, ok := settings["client"].(*http.Client); ok && client != nil {
		value.Client = client
	}
	return value
}

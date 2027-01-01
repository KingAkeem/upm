// Package github publishes already-built files as GitHub Releases using the gh
// and git command-line tools. It never builds files or creates tags.
package github

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/KingAkeem/upm/pkg/registry"
)

const Type = "github"

var (
	validRepository = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)
	originURL       = regexp.MustCompile(`^(?:git@github\.com:|ssh://git@github\.com/|https://(?:[^/@]+@)?github\.com/)([^/]+/[^/]+?)(?:\.git)?/?$`)
)

var errUnsupported = errors.New("github only supports publish")

type GithubRegistry struct {
	// run executes a command in the working directory and returns its standard
	// output.
	run func(name string, args ...string) (string, error)
}

func init() {
	registry.Register(Type, NewGithubRegistry)
}

func NewGithubRegistry(map[string]interface{}) registry.Registry {
	return &GithubRegistry{run: runCommand}
}

func runCommand(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Stderr = os.Stderr
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

func (g *GithubRegistry) Type() string { return Type }

func (g *GithubRegistry) Fetch(string) (registry.Package, error) {
	return nil, errUnsupported
}

func (g *GithubRegistry) Inspect(string, time.Time) (registry.Inspection, error) {
	return registry.Inspection{}, errUnsupported
}

// Publish creates a draft release, uploads every file and only then makes the
// release public. With options.Check it stops before creating anything.
func (g *GithubRegistry) Publish(options registry.PublishOptions) error {
	repository, tag := options.Package, options.Tag
	if !validRepository.MatchString(repository) {
		return fmt.Errorf("package must be a repository in owner/name form, not %q", repository)
	}
	if tag == "" || strings.HasPrefix(tag, "-") {
		return fmt.Errorf("invalid tag %q", tag)
	}
	if (len(options.Assets) == 0) != options.NoAssets {
		return errors.New("provide at least one --asset, or --no-assets for a release without files")
	}

	// Catch interrupts so the temporary directory is removed and an interrupted
	// upload is never made public.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupts)

	if options.NotesFile != "" {
		if info, err := os.Stat(options.NotesFile); err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("notes file %q is not a readable file", options.NotesFile)
		}
	}
	if err := g.checkSource(repository, tag); err != nil {
		return err
	}

	temporary, err := os.MkdirTemp("", "upm-release-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)

	var files []string
	if !options.NoAssets {
		if files, err = releaseFiles(options.Assets, temporary); err != nil {
			return err
		}
		for _, file := range files {
			fmt.Printf("Asset: %s\n", file)
		}
	}

	if options.Check {
		fmt.Println("Success: GitHub release passed checks. Nothing was created.")
		return nil
	}
	if len(interrupts) > 0 {
		return errors.New("interrupted before the release was created")
	}

	create := append([]string{"release", "create", tag}, files...)
	create = append(create, "--repo", "github.com/"+repository, "--verify-tag", "--draft", "--title", tag)
	if options.NotesFile != "" {
		create = append(create, "--notes-file", options.NotesFile)
	} else {
		create = append(create, "--generate-notes")
	}
	if options.Prerelease {
		create = append(create, "--prerelease")
	}
	leftover := fmt.Sprintf("check https://github.com/%s/releases for a leftover draft", repository)
	if _, err := g.run("gh", create...); err != nil {
		return fmt.Errorf("create draft release (%s): %w", leftover, err)
	}
	if len(interrupts) > 0 {
		return fmt.Errorf("interrupted, so the release was not made public; %s", leftover)
	}
	url, err := g.run("gh", "release", "edit", tag, "--repo", "github.com/"+repository, "--draft=false")
	if err != nil {
		return fmt.Errorf("publish draft release (%s): %w", leftover, err)
	}
	fmt.Printf("Success: GitHub release published. %s\n", url)
	return nil
}

// checkSource verifies that the working directory is the named repository, that
// the pushed tag is the commit checked out, and that no release uses the tag.
func (g *GithubRegistry) checkSource(repository, tag string) error {
	if _, err := g.run("gh", "auth", "status", "--hostname", "github.com"); err != nil {
		return fmt.Errorf("gh must be installed and signed in (gh auth login): %w", err)
	}

	origin, err := g.run("git", "remote", "get-url", "origin")
	if err != nil {
		return fmt.Errorf("read the origin remote: %w", err)
	}
	match := originURL.FindStringSubmatch(origin)
	if match == nil {
		return errors.New("the origin remote is not a github.com repository")
	}
	if !strings.EqualFold(match[1], repository) {
		return fmt.Errorf("origin is %q, not the requested repository %q", match[1], repository)
	}

	changes, err := g.run("git", "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return fmt.Errorf("git status: %w", err)
	}
	if changes != "" {
		return errors.New("tracked files have uncommitted changes")
	}

	ref := "refs/tags/" + tag
	if _, err := g.run("git", "check-ref-format", ref); err != nil {
		return fmt.Errorf("invalid tag %q: %w", tag, err)
	}
	head, err := g.run("git", "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("read the current commit: %w", err)
	}
	// An annotated tag also lists the commit it points to, as ref^{}.
	listing, err := g.run("git", "ls-remote", "origin", ref, ref+"^{}")
	if err != nil {
		return fmt.Errorf("read tags from origin: %w", err)
	}
	commits := make(map[string]string)
	for _, line := range strings.Split(listing, "\n") {
		if fields := strings.Fields(line); len(fields) == 2 {
			commits[fields[1]] = fields[0]
		}
	}
	commit := commits[ref+"^{}"]
	if commit == "" {
		commit = commits[ref]
	}
	if commit == "" {
		return fmt.Errorf("tag %q has not been pushed to origin", tag)
	}
	if commit != head {
		return fmt.Errorf("tag %q on origin is not the current commit", tag)
	}

	// This listing includes drafts.
	tags, err := g.run("gh", "api", "--hostname", "github.com", "--paginate",
		"repos/"+repository+"/releases", "--jq", ".[].tag_name")
	if err != nil {
		return fmt.Errorf("list existing releases: %w", err)
	}
	for _, existing := range strings.Split(tags, "\n") {
		if existing == tag {
			return fmt.Errorf("a release for tag %q already exists, possibly as a draft", tag)
		}
	}
	return nil
}

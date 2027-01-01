package github

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KingAkeem/upm/pkg/registry"
)

const head = "1111111111111111111111111111111111111111"

// fake answers the git and gh commands of a releasable repository. Entries in
// outputs and failures override by command prefix.
type fake struct {
	outputs  map[string]string
	failures map[string]bool
	calls    []string
}

func (f *fake) run(name string, args ...string) (string, error) {
	command := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, command)
	for prefix := range f.failures {
		if strings.HasPrefix(command, prefix) {
			return "", errors.New("exit status 1")
		}
	}
	for prefix, output := range f.outputs {
		if strings.HasPrefix(command, prefix) {
			return output, nil
		}
	}
	switch {
	case strings.HasPrefix(command, "git remote"):
		return "git@github.com:Owner/Demo.git", nil
	case strings.HasPrefix(command, "git rev-parse"):
		return head, nil
	case strings.HasPrefix(command, "git ls-remote"):
		return head + "\trefs/tags/v1.0.0", nil
	}
	return "", nil
}

func (f *fake) changed() []string {
	var calls []string
	for _, call := range f.calls {
		if strings.HasPrefix(call, "gh release") {
			calls = append(calls, call)
		}
	}
	return calls
}

func write(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func options(t *testing.T) registry.PublishOptions {
	t.Helper()
	asset := write(t, filepath.Join(t.TempDir(), "demo.tar.gz"), "data")
	return registry.PublishOptions{Package: "owner/demo", Tag: "v1.0.0", Assets: []string{asset}}
}

func TestPublishCreatesDraftThenPublishes(t *testing.T) {
	f := &fake{}
	opts := options(t)
	opts.Prerelease = true
	if err := (&GithubRegistry{run: f.run}).Publish(opts); err != nil {
		t.Fatal(err)
	}
	calls := f.changed()
	if len(calls) != 2 {
		t.Fatalf("release commands = %v", calls)
	}
	for _, want := range []string{"release create v1.0.0", opts.Assets[0], "SHA256SUMS", "--repo github.com/owner/demo", "--verify-tag", "--draft", "--generate-notes", "--prerelease"} {
		if !strings.Contains(calls[0], want) {
			t.Errorf("create command lacks %q: %s", want, calls[0])
		}
	}
	if !strings.HasPrefix(calls[1], "gh release edit v1.0.0") || !strings.HasSuffix(calls[1], "--draft=false") {
		t.Errorf("unexpected publish command: %s", calls[1])
	}
}

func TestPublishCheckCreatesNothing(t *testing.T) {
	f := &fake{}
	opts := options(t)
	opts.Check = true
	if err := (&GithubRegistry{run: f.run}).Publish(opts); err != nil {
		t.Fatal(err)
	}
	if calls := f.changed(); len(calls) != 0 {
		t.Fatalf("check ran %v", calls)
	}
}

func TestPublishNoAssets(t *testing.T) {
	f := &fake{}
	opts := options(t)
	opts.Assets, opts.NoAssets = nil, true
	if err := (&GithubRegistry{run: f.run}).Publish(opts); err != nil {
		t.Fatal(err)
	}
	if calls := f.changed(); len(calls) != 2 || strings.Contains(calls[0], "SHA256SUMS") {
		t.Fatalf("release commands = %v", calls)
	}
}

func TestPublishAnnotatedTag(t *testing.T) {
	f := &fake{outputs: map[string]string{
		"git ls-remote": "2222\trefs/tags/v1.0.0\n" + head + "\trefs/tags/v1.0.0^{}",
	}}
	if err := (&GithubRegistry{run: f.run}).Publish(options(t)); err != nil {
		t.Fatal(err)
	}
}

func TestPublishRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		fake *fake
		want string
	}{
		"signed out":   {&fake{failures: map[string]bool{"gh auth": true}}, "signed in"},
		"wrong repo":   {&fake{outputs: map[string]string{"git remote": "https://github.com/owner/other"}}, "not the requested"},
		"other host":   {&fake{outputs: map[string]string{"git remote": "https://example.com/owner/demo"}}, "not a github.com"},
		"dirty":        {&fake{outputs: map[string]string{"git status": " M main.go"}}, "uncommitted"},
		"unpushed tag": {&fake{outputs: map[string]string{"git ls-remote": ""}}, "not been pushed"},
		"moved tag":    {&fake{outputs: map[string]string{"git ls-remote": "2222\trefs/tags/v1.0.0"}}, "not the current commit"},
		"existing":     {&fake{outputs: map[string]string{"gh api": "v0.9.0\nv1.0.0"}}, "already exists"},
		"create fails": {&fake{failures: map[string]bool{"gh release create": true}}, "leftover draft"},
		"edit fails":   {&fake{failures: map[string]bool{"gh release edit": true}}, "leftover draft"},
	} {
		t.Run(name, func(t *testing.T) {
			err := (&GithubRegistry{run: tc.fake.run}).Publish(options(t))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if !strings.HasSuffix(name, "fails") && len(tc.fake.changed()) != 0 {
				t.Fatalf("refused publish ran %v", tc.fake.changed())
			}
		})
	}
}

func TestPublishRejectsBadArguments(t *testing.T) {
	for _, change := range []func(*registry.PublishOptions){
		func(o *registry.PublishOptions) { o.Package = "demo" },
		func(o *registry.PublishOptions) { o.Tag = "-d" },
		func(o *registry.PublishOptions) { o.Assets = nil },
		func(o *registry.PublishOptions) { o.NoAssets = true },
		func(o *registry.PublishOptions) { o.NotesFile = "missing.md" },
	} {
		f := &fake{}
		opts := options(t)
		change(&opts)
		if err := (&GithubRegistry{run: f.run}).Publish(opts); err == nil || len(f.calls) != 0 {
			t.Errorf("%+v: error = %v, calls = %v", opts, err, f.calls)
		}
	}
}

func TestReleaseFiles(t *testing.T) {
	source, out := t.TempDir(), t.TempDir()
	asset := write(t, filepath.Join(source, "a.bin"), "abc")
	files, err := releaseFiles([]string{filepath.Join(source, "*.bin"), asset}, out)
	if err != nil || len(files) != 2 {
		t.Fatalf("files = %v, err = %v", files, err)
	}
	const sum = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	data, err := os.ReadFile(files[1])
	if err != nil || string(data) != sum+"  a.bin\n" {
		t.Fatalf("checksums = %q, err = %v", data, err)
	}

	// A supplied list is verified, not replaced.
	list := write(t, filepath.Join(source, "SHA256SUMS"), sum+" *./a.bin\n")
	if files, err = releaseFiles([]string{asset, list}, out); err != nil || len(files) != 2 || files[1] != list {
		t.Fatalf("files = %v, err = %v", files, err)
	}
	for _, content := range []string{"", "00  a.bin\n", sum + "  a.bin\n" + sum + "  gone\n"} {
		write(t, list, content)
		if _, err := releaseFiles([]string{asset, list}, out); err == nil {
			t.Errorf("accepted checksum list %q", content)
		}
	}

	other := t.TempDir()
	for _, pattern := range []string{
		filepath.Join(source, "*.none"),
		write(t, filepath.Join(source, "empty"), ""),
		write(t, filepath.Join(source, "has space"), "x"),
		write(t, filepath.Join(source, ".hidden"), "x"),
		write(t, filepath.Join(other, "a.bin"), "x"),
		source,
	} {
		if _, err := releaseFiles([]string{asset, pattern}, out); err == nil {
			t.Errorf("accepted asset %q", pattern)
		}
	}
}

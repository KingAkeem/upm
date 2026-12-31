package npm

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestVersionFallback(t *testing.T) {
	for _, tc := range []struct {
		name     string
		versions []string
		want     string
	}{
		{"empty", nil, ""},
		{"numeric components", []string{"1.9.9", "1.10.2", "1.10.11"}, "1.10.11"},
		{"release outranks prerelease", []string{"2.0.0-rc.3", "2.0.0"}, "2.0.0"},
		{"numeric prerelease", []string{"1.0.0", "2.0.0-rc.2", "2.0.0-rc.10"}, "2.0.0-rc.10"},
		{"prerelease ordering", []string{"1.0.0-alpha", "1.0.0-alpha.10", "1.0.0-alpha.x"}, "1.0.0-alpha.x"},
		{"large numeric identifier", []string{"1.0.0-99999999999999999999", "1.0.0-100000000000000000000"}, "1.0.0-100000000000000000000"},
		{"longer prerelease", []string{"1.0.0-beta", "1.0.0-beta.1"}, "1.0.0-beta.1"},
		{"build metadata tie", []string{"1.0.0+a", "1.0.0+b"}, "1.0.0+b"},
		{"original key", []string{"1.0.0", "v2.0.0+build.01"}, "v2.0.0+build.01"},
		{"ignore invalid", []string{"next", "1.0.0", "2.0.0-01", "3.0.0+", "04.0.0"}, "1.0.0"},
		{"no valid version", []string{"next", "1.2", "1.2.3-alpha..beta"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Package{Versions: make(map[string]Version)}
			for _, v := range tc.versions {
				p.Versions[v] = Version{Version: v}
			}
			if got := p.Version(); got != tc.want {
				t.Errorf("Version() = %q, want %q", got, tc.want)
			}
			if got := p.Latest().Version; got != tc.want {
				t.Errorf("Latest().Version = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestVersionPrefersLatestTagOverHigherVersion(t *testing.T) {
	p := Package{Versions: map[string]Version{"1.0.0": {}, "2.0.0": {}}}
	p.DistTags.Latest = "1.0.0"
	if got := p.Version(); got != "1.0.0" {
		t.Errorf("Version() = %q, want the latest tag", got)
	}
}

func TestInspectWithoutLatestUsesOneRelease(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{
			"name":"demo",
			"versions":{
				"1.9.0":{"license":"MIT","repository":"https://example.com/old"},
				"1.10.0":{"license":"ISC","repository":"https://example.com/new","deprecated":"use a replacement"}
			},
			"time":{"1.9.0":"2025-01-01T00:00:00Z","1.10.0":"2026-02-03T04:05:06Z"}
		}`)
	}))
	defer server.Close()

	reg := NewNpmRegistry(map[string]interface{}{"url": server.URL, "client": server.Client()})
	info, err := reg.Inspect("demo", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	wantTime := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	if info.LatestVersion != "1.10.0" || info.License != "ISC" || info.RepositoryURL != "https://example.com/new" ||
		info.Deprecated == nil || !*info.Deprecated || info.PublishedAt == nil || !info.PublishedAt.Equal(wantTime) {
		t.Fatalf("expected metadata from 1.10.0, got %#v", info)
	}
}

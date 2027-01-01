package npm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/KingAkeem/upm/pkg/registry"
)

var Type string = "npm"

type NpmRegistry struct {
	URL     string
	Client  *http.Client
	command func(name string, arg ...string) *exec.Cmd
}

func init() {
	registry.Register(Type, NewNpmRegistry)
}

func (n *NpmRegistry) Fetch(name string) (registry.Package, error) {
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("name must be specified")
	}

	uri, err := url.JoinPath(n.URL, name)
	if err != nil {
		return nil, err
	}

	resp, err := n.Client.Get(uri)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, registry.NewPackageNotFoundError(name, Type)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("npm registry returned %s", resp.Status)
	}

	item := new(Package)
	err = json.NewDecoder(resp.Body).Decode(&item)
	if err != nil {
		return nil, err
	}

	return item, nil
}

func (n *NpmRegistry) Inspect(name string, now time.Time) (registry.Inspection, error) {
	value, err := n.Fetch(name)
	if err != nil {
		return registry.Inspection{}, err
	}
	item := value.(*Package)
	latest := item.Latest()
	deprecated := strings.TrimSpace(latest.Deprecated) != ""
	inspection := registry.Inspection{
		Registry:      Type,
		Name:          item.Name(),
		LatestVersion: item.Version(),
		License:       item.License(),
		Maintainers:   item.MaintainerNames(),
		Deprecated:    &deprecated,
		PackageURL:    "https://www.npmjs.com/package/" + item.Name(),
		RepositoryURL: item.RepositoryURL(),
	}
	if publishedAt, ok := item.Times[item.Version()]; ok {
		inspection.PublishedAt = &publishedAt
	}
	if updatedAt, ok := item.Times["modified"]; ok {
		inspection.UpdatedAt = &updatedAt
	}
	inspection.InferWarnings(now)
	return inspection, nil
}

func (n *NpmRegistry) Type() string {
	return Type
}

func (n *NpmRegistry) Publish(options registry.PublishOptions) error {
	data, err := os.ReadFile("package.json")
	if err != nil {
		return err
	}
	// Like npm, accept a single leading UTF-8 byte order mark.
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	// npm reads the exact "name" property. Decoding into a struct would
	// also accept other spellings such as "Name".
	var manifest map[string]json.RawMessage
	if err := json.Unmarshal(data, &manifest); err != nil {
		return fmt.Errorf("read package.json: %w", err)
	}
	var name string
	if err := json.Unmarshal(manifest["name"], &name); err != nil || strings.TrimSpace(name) == "" {
		return fmt.Errorf("package.json must have a non-empty name")
	}
	if name != options.Package {
		return fmt.Errorf("package.json name %q does not match requested package %q", name, options.Package)
	}

	cmdFunc := n.command
	if cmdFunc == nil {
		cmdFunc = exec.Command
	}
	args := []string{"publish"}
	if options.Check {
		args = append(args, "--dry-run")
	}
	publishCmd := cmdFunc("npm", args...)
	publishCmd.Stdin = os.Stdin
	publishCmd.Stdout = os.Stdout
	publishCmd.Stderr = os.Stderr
	if err := publishCmd.Run(); err != nil {
		return err
	}
	if options.Check {
		fmt.Println("Success: NPM package passed checks. Nothing was uploaded.")
		return nil
	}
	fmt.Printf("Success: NPM package successfully uploaded to %s.\n", Type)
	return nil
}

func NewNpmRegistry(settings map[string]interface{}) registry.Registry {
	value := &NpmRegistry{URL: "https://registry.npmjs.com", Client: http.DefaultClient}
	if configuredURL, ok := settings["url"].(string); ok && configuredURL != "" {
		value.URL = configuredURL
	}
	if client, ok := settings["client"].(*http.Client); ok && client != nil {
		value.Client = client
	}
	return value
}

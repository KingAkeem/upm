package registry

import (
	"fmt"
	"time"
)

type Registry interface {
	Type() string
	Fetch(name string) (Package, error)
	Inspect(name string, now time.Time) (Inspection, error)
	Publish(options PublishOptions) error
}

type PublishOptions struct {
	Package string
	Account string
	// Check builds and validates the package without uploading it.
	Check bool

	// The remaining fields apply to release publishing.
	Tag        string
	Assets     []string // file paths or glob patterns
	NoAssets   bool
	NotesFile  string // empty means generated notes
	Prerelease bool
}

type RegistryFactory func(settings map[string]interface{}) Registry

var registry = make(map[string]RegistryFactory)

func Register(registryType string, r RegistryFactory) {
	registry[registryType] = r
}

func Create(registryType string, settings map[string]interface{}) (Registry, error) {
	factory, exists := registry[registryType]
	if !exists {
		return nil, fmt.Errorf("registry type '%s' can not be found", registryType)
	}
	return factory(settings), nil
}

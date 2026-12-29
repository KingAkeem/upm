package registry

import (
	"testing"
	"time"
)

type stubRegistry struct {
	name string
}

func (s stubRegistry) Type() string                       { return s.name }
func (s stubRegistry) Fetch(name string) (Package, error) { return nil, nil }
func (s stubRegistry) Inspect(name string, now time.Time) (Inspection, error) {
	return Inspection{Registry: s.name, Name: name}, nil
}
func (s stubRegistry) Publish(options PublishOptions) error { return nil }

func TestRegisterAndCreate(t *testing.T) {
	const name = "test-stub-registry"
	Register(name, func(settings map[string]interface{}) Registry {
		return stubRegistry{name: name}
	})

	created, err := Create(name, nil)
	if err != nil {
		t.Fatalf("Create(%q) returned unexpected error: %v", name, err)
	}
	if created.Type() != name {
		t.Fatalf("created.Type() = %q, want %q", created.Type(), name)
	}

	if _, err := Create("unknown-registry-type", nil); err == nil {
		t.Fatal("expected error for unknown registry type, got nil")
	}
}

func TestPackageNotFoundError(t *testing.T) {
	err := NewPackageNotFoundError("left-pad", "npm")
	if got := err.Error(); got != "package left-pad was not found in npm" {
		t.Fatalf("Error() = %q, want %q", got, "package left-pad was not found in npm")
	}
}

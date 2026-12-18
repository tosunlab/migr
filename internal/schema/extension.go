package schema

import (
	"errors"
	"fmt"
	"strings"
)

// Extension is one database extension installed into the namespace, such as PostgreSQL's pgcrypto.
type Extension struct {
	// Name is the extension's own name, as the server's catalog of available extensions spells it.
	Name string `json:"name"`
	ExtensionDef
	// Beyond marks an extension the operation set cannot express.
	Beyond *Unrepresented `json:"beyond,omitempty"`
}

// ExtensionDef is what an extension is installed at, an absent version meaning whichever one the server installs.
type ExtensionDef struct {
	// Version is the installed version, which a driver always reads and a migration may leave out to accept any.
	Version *string `json:"version,omitempty"`
}

// Equal reports whether two definitions agree on a version, an absent one agreeing with every version.
func (d ExtensionDef) Equal(other ExtensionDef) bool {
	if d.Version == nil || other.Version == nil {
		return true
	}

	return *d.Version == *other.Version
}

// Validate reports a stated version no server could name, which an empty or padded one is.
func (d ExtensionDef) Validate() error {
	if d.Version == nil {
		return nil
	}

	if strings.TrimSpace(*d.Version) == "" || strings.TrimSpace(*d.Version) != *d.Version {
		return fmt.Errorf("version %q is empty or padded; omit it for the server's default", *d.Version)
	}

	return nil
}

// Validate reports whether the extension names itself and states a version a server could name.
func (e Extension) Validate() error {
	if strings.TrimSpace(e.Name) == "" {
		return errors.New("an extension has no name")
	}

	if err := e.ExtensionDef.Validate(); err != nil {
		return fmt.Errorf("extension %q: %w", e.Name, err)
	}

	return e.Beyond.Validate()
}

// Equal reports whether two extensions are the same extension at the same version.
func (e Extension) Equal(other Extension) bool {
	return e.Name == other.Name && e.ExtensionDef.Equal(other.ExtensionDef) && e.Beyond.Equal(other.Beyond)
}

// Extension returns the extension of the given name, and whether the namespace holds one.
func (s Snapshot) Extension(name string) (Extension, bool) {
	for _, extension := range s.Extensions {
		if extension.Name == name {
			return extension, true
		}
	}

	return Extension{}, false
}

// validateExtensionNames reports an extension with no name, or a name two extensions claim.
func (s Snapshot) validateExtensionNames() error {
	seen := make(map[string]bool, len(s.Extensions))

	for _, extension := range s.Extensions {
		if strings.TrimSpace(extension.Name) == "" {
			return errors.New("an extension has no name")
		}

		if seen[extension.Name] {
			return fmt.Errorf("two extensions claim the name %q", extension.Name)
		}

		seen[extension.Name] = true
	}

	return nil
}

// installed renders where an extension stands, for the line a comparison prints.
func installed(def ExtensionDef) string {
	if def.Version == nil {
		return "default version"
	}

	return "version " + quoted(*def.Version)
}

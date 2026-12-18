package migr

import (
	"context"
	"fmt"
	"strings"
)

// ExtensionDef is what an extension is installed at, an absent version meaning the server's default one.
type ExtensionDef struct {
	// Version is the installed version, absent when it is the one the server installs by default.
	Version *string `json:"version,omitempty"`
}

// Release returns a pointer to an extension's version, which ExtensionDef carries by pointer so an absent one is distinct.
func Release(version string) *string {
	return &version
}

// check reports a stated version no server could name, which an empty or padded one is.
func (d ExtensionDef) check() error {
	if d.Version == nil {
		return nil
	}

	if strings.TrimSpace(*d.Version) == "" || strings.TrimSpace(*d.Version) != *d.Version {
		return fmt.Errorf("version %q is empty or padded; omit it for the server's default", *d.Version)
	}

	return nil
}

// Extension is a change to a database extension, built up and then applied in one call.
type Extension struct {
	build *builder
	name  string
}

// Apply emits everything built against this extension, and returns the first problem found.
func (x *Extension) Apply(ctx context.Context) error {
	return x.build.apply(ctx)
}

// Name returns the extension these changes act on.
func (x *Extension) Name() string {
	return x.name
}

// Create installs the extension at the version the server installs by default.
func (x *Extension) Create() *Extension {
	x.build.add(&CreateExtension{Extension: x.name})

	return x
}

// CreateVersion installs the extension at the version named, rather than the server's default.
func (x *Extension) CreateVersion(version string) *Extension {
	x.build.add(&CreateExtension{Extension: x.name, ExtensionDef: ExtensionDef{Version: &version}})

	return x
}

// Drop removes the extension, and with it everything it installed, which Was makes reversible.
func (x *Extension) Drop() *ExtensionRecord {
	op := &DropExtension{Extension: x.name}
	x.build.add(op)

	return &ExtensionRecord{Extension: x, record: func(d *ExtensionDef) { op.From = d }}
}

// ExtensionRecord is an extension change that may record the version it was installed at before it.
type ExtensionRecord struct {
	*Extension
	record func(*ExtensionDef)
}

// Was records the version the extension was installed at; without it the drop cannot be undone.
func (r *ExtensionRecord) Was(version string) *Extension {
	r.record(&ExtensionDef{Version: &version})

	return r.Extension
}

// WasDefault records that the extension was installed at the server's default version, which the drop can undo.
func (r *ExtensionRecord) WasDefault() *Extension {
	r.record(&ExtensionDef{})

	return r.Extension
}

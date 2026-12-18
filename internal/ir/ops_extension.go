package ir

import "github.com/tosunlab/migr/internal/schema"

// ExtensionDef is what an extension is installed at, an absent version meaning the server's default one.
type ExtensionDef = schema.ExtensionDef

// CreateExtension installs an extension into the namespace, at the server's default version unless one is stated.
type CreateExtension struct {
	Extension string `json:"extension"`
	ExtensionDef
}

// Kind returns the operation's discriminator.
func (o CreateExtension) Kind() Kind { return KindCreateExtension }

// Destructive reports whether the operation can lose data.
func (o CreateExtension) Destructive() bool { return false }

// Reverse drops the extension, recording the version it installed so that drop is reversible in turn.
func (o CreateExtension) Reverse() (Operation, error) {
	return DropExtension{Extension: o.Extension, From: new(o.ExtensionDef)}, nil
}

func (o CreateExtension) isOperation() {}

// MarshalJSON renders the operation with its discriminator first.
func (o CreateExtension) MarshalJSON() ([]byte, error) {
	type alias CreateExtension

	return marshalOp(KindCreateExtension, alias(o))
}

// Validate reports whether the operation names an extension and a version a server could name.
func (o CreateExtension) Validate() error {
	if err := requireName("extension", o.Extension); err != nil {
		return err
	}

	return o.ExtensionDef.Validate()
}

// DropExtension removes an extension, and with it every object it installed and the rows any of them held.
type DropExtension struct {
	Extension string        `json:"extension"`
	From      *ExtensionDef `json:"from,omitempty"`
}

// Kind returns the operation's discriminator.
func (o DropExtension) Kind() Kind { return KindDropExtension }

// Destructive reports whether the operation can lose data.
func (o DropExtension) Destructive() bool { return true }

// Reverse reinstalls the extension at the recorded version, its objects as new and any rows they held gone.
func (o DropExtension) Reverse() (Operation, error) {
	if o.From == nil {
		return nil, missingFrom(KindDropExtension, "extension version")
	}

	return CreateExtension{Extension: o.Extension, ExtensionDef: *o.From}, nil
}

func (o DropExtension) isOperation() {}

// MarshalJSON renders the operation with its discriminator first.
func (o DropExtension) MarshalJSON() ([]byte, error) {
	type alias DropExtension

	return marshalOp(KindDropExtension, alias(o))
}

// Validate reports whether the operation names an extension and records a version a server could name.
func (o DropExtension) Validate() error {
	if err := requireName("extension", o.Extension); err != nil {
		return err
	}

	if o.From == nil {
		return nil
	}

	return o.From.Validate()
}

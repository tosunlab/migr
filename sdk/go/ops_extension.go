package migr

// CreateExtension installs an extension into the namespace, at the server's default version unless one is stated.
type CreateExtension struct {
	// Extension is the extension's own name, as the server's catalog of available extensions spells it.
	Extension string `json:"extension"`
	ExtensionDef
}

// Kind names this operation, which is create_extension.
func (o CreateExtension) Kind() Kind { return KindCreateExtension }

// MarshalJSON renders the operation with its discriminator first.
func (o CreateExtension) MarshalJSON() ([]byte, error) {
	type alias CreateExtension

	return marshalOp(KindCreateExtension, alias(o))
}

// check reports an extension created with no name, or at a version no server could name.
func (o CreateExtension) check() error {
	if err := requireName("extension", o.Extension); err != nil {
		return err
	}

	return o.ExtensionDef.check()
}

// DropExtension removes an extension, and with it every object it installed and the rows any of them held.
type DropExtension struct {
	// Extension is the extension's own name.
	Extension string `json:"extension"`
	// From records the version it was installed at, without which the drop cannot be undone.
	From *ExtensionDef `json:"from,omitempty"`
}

// Kind names this operation, which is drop_extension.
func (o DropExtension) Kind() Kind { return KindDropExtension }

// MarshalJSON renders the operation with its discriminator first.
func (o DropExtension) MarshalJSON() ([]byte, error) {
	type alias DropExtension

	return marshalOp(KindDropExtension, alias(o))
}

// check reports a drop that names no extension, or records a version no server could name.
func (o DropExtension) check() error {
	if err := requireName("extension", o.Extension); err != nil {
		return err
	}

	if o.From == nil {
		return nil
	}

	return o.From.check()
}

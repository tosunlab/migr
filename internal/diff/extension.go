package diff

import (
	"fmt"
	"slices"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// planExtensions emits what the two schemas' extensions differ by, creating in name order and dropping in reverse.
func (d *differ) planExtensions() {
	for _, extension := range slices.Backward(d.from.Extensions) {
		if _, kept := d.to.Extension(extension.Name); !kept {
			d.dropExtension(extension)
		}
	}

	for _, extension := range d.to.Extensions {
		before, existed := d.from.Extension(extension.Name)
		if !existed {
			d.createExtension(extension)

			continue
		}

		if !before.Equal(extension) {
			d.refuse(ir.KindCreateExtension, extension.Name, reinstalled(before, extension))
		}
	}
}

// createExtension emits an extension the target schema holds and this one does not.
func (d *differ) createExtension(extension schema.Extension) {
	if marked := markedBeyond(extension.Beyond); marked != "" {
		d.refuse(ir.KindCreateExtension, extension.Name, marked)

		return
	}

	d.emit(ir.CreateExtension{Extension: extension.Name, ExtensionDef: extension.ExtensionDef})
}

// dropExtension emits an extension this schema holds and the target does not, recording the version it was at.
func (d *differ) dropExtension(extension schema.Extension) {
	if marked := markedBeyond(extension.Beyond); marked != "" {
		d.refuse(ir.KindDropExtension, extension.Name, marked)

		return
	}

	d.emit(ir.DropExtension{Extension: extension.Name, From: new(extension.ExtensionDef)})
}

// reinstalled says why an extension both schemas hold at different versions is not proposed, and what to run instead.
func reinstalled(before, after schema.Extension) string {
	if marked := markedBeyond(before.Beyond); marked != "" {
		return marked
	}

	if marked := markedBeyond(after.Beyond); marked != "" {
		return marked
	}

	return fmt.Sprintf("installed at version %q and wanted at version %q; a diff never changes an "+
		"installed extension's version, since an upgrade is reversible only where the extension "+
		"ships a way back. Leave the version out where the extension is created, so whichever "+
		"version the server holds agrees, and upgrade it on the server itself",
		*before.Version, *after.Version)
}

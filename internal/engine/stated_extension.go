package engine

import (
	"fmt"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// extensionIdentity names an extension in the ledger, apart from every table of the same name.
func extensionIdentity(name string) string {
	return separator + "extension" + separator + name
}

// statedCreateExtension reports an extension this schema already holds.
func statedCreateExtension(op ir.CreateExtension, live *schema.Snapshot) []string {
	if _, held := live.Extension(op.Extension); held {
		return []string{fmt.Sprintf("this schema already holds an extension %q", op.Extension)}
	}

	return nil
}

// statedDropExtension reports an extension not there, or one installed at another version than recorded.
func statedDropExtension(op ir.DropExtension, live *schema.Snapshot) []string {
	extension, held := live.Extension(op.Extension)
	if !held {
		return absent("extension", op.Extension)
	}

	if op.From == nil {
		return nil
	}

	var found []string

	if extension.Beyond != nil {
		found = append(found, fmt.Sprintf("the extension is one create_extension cannot reinstall: %s",
			extension.Beyond.Detail))
	}

	if !extension.ExtensionDef.Equal(*op.From) {
		found = append(found, fmt.Sprintf("its recorded version (%q) is not the one installed (%q)",
			*op.From.Version, *extension.Version))
	}

	return found
}

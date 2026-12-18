package fold

import (
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// createExtension folds a newly installed extension onto the schema, in a namespace of its own.
func (f *folder) createExtension(at int32, op ir.CreateExtension) {
	if _, taken := f.held.Extension(op.Extension); taken {
		f.refuse(at, op.Kind(), op.Extension, "this schema already holds an extension of that name")

		return
	}

	f.held.Extensions = append(f.held.Extensions, schema.Extension{Name: op.Extension,
		ExtensionDef: op.ExtensionDef})
}

// dropExtension folds an extension away.
func (f *folder) dropExtension(at int32, op ir.DropExtension) {
	if _, held := f.held.Extension(op.Extension); !held {
		f.refuse(at, op.Kind(), op.Extension, "this schema holds no such extension")

		return
	}

	kept := make([]schema.Extension, 0, len(f.held.Extensions))

	for _, one := range f.held.Extensions {
		if one.Name != op.Extension {
			kept = append(kept, one)
		}
	}

	f.held.Extensions = kept
}

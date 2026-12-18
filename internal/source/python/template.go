package python

// Ext is the extension a Python migration is stored under, and the one migr create writes.
const Ext = ".py"

// Exts are every extension migr-runtime-python loads, which sdk/python's EXTENSIONS is held to.
var Exts = []string{Ext}

// SDK is the package a Python migration imports, which a new project adds with pip install.
const SDK = "migr"

// Template is the file migr create writes, whose example up and down both run against the real SDK.
//
// Its body is a working example rather than an empty skeleton, so every call it shows is one the SDK
// accepts -- which a test proves by running this file's up and down through it. Replace the example
// with the migration's own change; a down may be deleted, and migr derives the inverse from what up
// emits, or declared absent with `irreversible = "<reason>"` (one or the other, never both).
const Template = `"""What this migration does. Rename the file to something the next reader will recognize.

migr reads a migration as the module-level names it defines: up and either down or an
irreversible reason, and may also declare its dependencies and the other names the loader
recognizes:

    dependencies = ["20260727T153000"]

A column is NOT NULL unless the chain says null, and nothing is emitted until apply -- a chain
built without it emits nothing, which migr fails rather than reporting a change it never made.
Replace the example below with your own change.
"""

from migr import Column, TableDef, t


def up(s):
    """up performs the change, and every operation it emits runs in one transaction."""
    (
        s.create_table("users")
        .column("id", t.uuid())
        .column("email", t.string(255))
        .column("nickname", t.text()).null()
        .primary_key("id")
        .apply()
    )


def down(s):
    """down undoes it; delete this function and migr derives the inverse from what up emitted."""
    (
        s.table("users")
        .drop()
        .was(
            TableDef(
                columns=[
                    Column(name="id", type=t.uuid()),
                    Column(name="email", type=t.string(255)),
                    Column(name="nickname", type=t.text(), nullable=True),
                ],
                primary_key=["id"],
            )
        )
        .apply()
    )
`

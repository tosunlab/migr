package golang

import (
	"path/filepath"
	"testing"
)

func TestTheRunnerIsBuiltInTheInnermostModuleHoldingTheMigrations(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "work")
	outer := module{path: "example.com/outer", dir: root}
	inner := module{path: "example.com/inner", dir: filepath.Join(root, "inner")}
	sibling := module{path: "example.com/innerx", dir: filepath.Join(root, "innerx")}

	for dir, want := range map[string]module{
		filepath.Join(root, "inner", "migrations"):                           inner,
		filepath.Join(root, "innerx", "migrations"):                          sibling,
		filepath.Join(root, "migrations"):                                    outer,
		filepath.Join(string(filepath.Separator), "elsewhere", "migrations"): outer,
	} {
		if got := owner([]module{outer, inner, sibling}, dir); got != want {
			t.Errorf("%s was placed in %s, want %s", dir, got.path, want.path)
		}
	}
}

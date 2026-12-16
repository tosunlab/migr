package ir

import (
	"errors"
	"testing"
)

func TestAnEmptyCommentIsRefusedSinceEveryEngineReadsItAsNone(t *testing.T) {
	for name, op := range map[string]SetComment{
		"new":   {Table: "users", Comment: new("")},
		"prior": {Table: "users", From: &CommentDef{Comment: new("")}},
	} {
		if err := op.Validate(); !errors.Is(err, errEmptyComment) {
			t.Errorf("an empty %s comment validated as %v, want errEmptyComment", name, err)
			t.Log("Two spellings of no comment would make one schema diff against itself.")
		}
	}
}

func TestSetCommentIsCarriedFromIRVersionFour(t *testing.T) {
	if got := Since(SetComment{Table: "users"}); got != 4 {
		t.Errorf("set_comment is carried from irVersion %d, want 4", got)
	}
}

package sqlite

import (
	"fmt"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// blankBytes are what SQLite's tokenizer reads as whitespace, and the empty statement's semicolon.
const blankBytes = " \t\n\f\r;"

// checkOneStatement refuses a read holding a second statement, since SQLite runs every statement a string holds.
func checkOneStatement(text string) error {
	end, err := firstStatementEnd(text)
	if err != nil {
		return fmt.Errorf("%w: splitting it into statements: %w", ErrQuery, err)
	}

	if !blank(text[end:]) {
		return fmt.Errorf("%w: it holds more than one statement, and SQLite would run every one of them, "+
			"so a later one could turn query_only off and write -- send each read on its own", ErrQuery)
	}

	return nil
}

// firstStatementEnd returns where the first statement SQLite's own tokenizer reads in text ends, past its semicolon.
func firstStatementEnd(text string) (int, error) {
	tls := libc.NewTLS()
	defer tls.Close()

	for i := range len(text) {
		if text[i] != ';' {
			continue
		}

		complete, err := isComplete(tls, text[:i+1])
		if err != nil {
			return 0, err
		}

		if complete {
			return i + 1, nil
		}
	}

	return len(text), nil
}

// isComplete asks sqlite3_complete whether text ends a statement, which is how SQLite's own shell splits its input.
func isComplete(tls *libc.TLS, text string) (bool, error) {
	p, err := libc.CString(text)
	if err != nil {
		return false, err
	}

	defer libc.Xfree(tls, p)

	return sqlite3.Xsqlite3_complete(tls, p) != 0, nil
}

// blank reports text holding no statement: only whitespace, comments and empty statements.
func blank(text string) bool {
	for i := 0; i < len(text); {
		switch {
		case isBlankByte(text[i]):
			i++
		case hasAt(text, i, "--"):
			i = pastOr(text, i+2, "\n")
		case hasAt(text, i, "/*"):
			i = pastOr(text, i+2, "*/")
		default:
			return false
		}
	}

	return true
}

// isBlankByte reports a byte SQLite's tokenizer skips between statements.
func isBlankByte(b byte) bool {
	for i := range len(blankBytes) {
		if blankBytes[i] == b {
			return true
		}
	}

	return false
}

// hasAt reports whether text holds a marker starting at an offset.
func hasAt(text string, at int, marker string) bool {
	return len(text)-at >= len(marker) && text[at:at+len(marker)] == marker
}

// pastOr returns the offset just past the next end marker from an offset, or the end of text where a comment runs to it.
func pastOr(text string, from int, end string) int {
	for i := from; i < len(text); i++ {
		if hasAt(text, i, end) {
			return i + len(end)
		}
	}

	return len(text)
}

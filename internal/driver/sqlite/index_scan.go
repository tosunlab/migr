package sqlite

import "strings"

// scanCreateIndex reads the key texts and partial predicate out of the CREATE statement SQLite stored verbatim for an index.
func scanCreateIndex(sql string) (keys []string, where string, ok bool) {
	open := topLevelParen(sql)
	if open < 0 {
		return nil, "", false
	}

	closed := matchParen(sql, open)
	if closed < 0 {
		return nil, "", false
	}

	return splitTopLevel(sql[open+1 : closed]), topLevelWhere(sql[closed+1:]), true
}

// generatedExpression reads the AS (...) expression of a generated column out of its recorded definition, cleaned.
func generatedExpression(definition string) (string, bool) {
	as := topLevelKeyword(definition, "AS")
	if as < 0 {
		return "", false
	}

	rel := topLevelParen(definition[as:])
	if rel < 0 {
		return "", false
	}

	open := as + rel

	closed := matchParen(definition, open)
	if closed < 0 {
		return "", false
	}

	return cleanText(definition[open+1 : closed]), true
}

// topLevelKeyword returns the index of the first bare keyword outside quotes, comments, and parentheses, or -1.
func topLevelKeyword(s, word string) int {
	depth := 0
	for i := 0; i < len(s); {
		if j := skip(s, i); j != i {
			i = j

			continue
		}

		switch {
		case s[i] == '(':
			depth++
			i++
		case s[i] == ')':
			depth--
			i++
		case depth == 0 && keywordAt(s, i, word):
			return i
		default:
			i++
		}
	}

	return -1
}

// isQuote reports whether a byte opens a quoted token: a string, an identifier, or a bracketed name.
func isQuote(b byte) bool {
	return b == '"' || b == '\'' || b == '`' || b == '['
}

// quoteEnd returns the index just past the quoted token that opens at i, or the end where it never closes.
func quoteEnd(s string, i int) int {
	closer := s[i]
	if closer == '[' {
		closer = ']'
	}

	for j := i + 1; j < len(s); j++ {
		if s[j] != closer {
			continue
		}

		if closer != ']' && j+1 < len(s) && s[j+1] == closer {
			j++

			continue
		}

		return j + 1
	}

	return len(s)
}

// lineComment reports whether a line comment opens at i.
func lineComment(s string, i int) bool {
	return s[i] == '-' && i+1 < len(s) && s[i+1] == '-'
}

// lineCommentEnd returns the index just past the newline that ends the line comment at i, or the end.
func lineCommentEnd(s string, i int) int {
	for j := i + 2; j < len(s); j++ {
		if s[j] == '\n' {
			return j + 1
		}
	}

	return len(s)
}

// blockComment reports whether a block comment opens at i.
func blockComment(s string, i int) bool {
	return s[i] == '/' && i+1 < len(s) && s[i+1] == '*'
}

// blockCommentEnd returns the index just past the block comment that opens at i, or the end where it never closes.
func blockCommentEnd(s string, i int) int {
	for j := i + 2; j+1 < len(s); j++ {
		if s[j] == '*' && s[j+1] == '/' {
			return j + 2
		}
	}

	return len(s)
}

// skip returns the index just past a quoted token or comment opening at i, or i itself when neither opens there.
func skip(s string, i int) int {
	switch {
	case isQuote(s[i]):
		return quoteEnd(s, i)
	case lineComment(s, i):
		return lineCommentEnd(s, i)
	case blockComment(s, i):
		return blockCommentEnd(s, i)
	default:
		return i
	}
}

// topLevelParen returns the index of the first '(' outside any quoted token or comment, or -1 when there is none.
func topLevelParen(s string) int {
	for i := 0; i < len(s); {
		if j := skip(s, i); j != i {
			i = j

			continue
		}

		if s[i] == '(' {
			return i
		}

		i++
	}

	return -1
}

// matchParen returns the index of the ')' that closes the '(' at open, honoring nesting, quotes, and comments.
func matchParen(s string, open int) int {
	depth := 0
	for i := open; i < len(s); {
		if j := skip(s, i); j != i {
			i = j

			continue
		}

		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}

		i++
	}

	return -1
}

// splitTopLevel splits a key list at the commas outside any quoted token, nested parentheses, or comment, cleaning each part.
func splitTopLevel(s string) []string {
	var parts []string

	depth, start := 0, 0
	for i := 0; i < len(s); {
		if j := skip(s, i); j != i {
			i = j

			continue
		}

		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, cleanText(s[start:i]))
				start = i + 1
			}
		}

		i++
	}

	return append(parts, cleanText(s[start:]))
}

// topLevelWhere returns the predicate after the first top-level WHERE keyword, cleaned, or "" when there is none.
func topLevelWhere(s string) string {
	for i := 0; i < len(s); {
		if j := skip(s, i); j != i {
			i = j

			continue
		}

		if s[i] == '(' {
			end := matchParen(s, i)
			if end < 0 {
				return ""
			}

			i = end + 1

			continue
		}

		if keywordAt(s, i, "WHERE") {
			return cleanText(s[i+len("WHERE"):])
		}

		i++
	}

	return ""
}

// cleanText strips comments from a fragment and trims it, so the text returned is the engine's own with nothing attached.
func cleanText(s string) string {
	return strings.TrimSpace(stripComments(s))
}

// stripComments replaces every comment outside a quoted token with a space, which is what the comment stood for.
func stripComments(s string) string {
	var b strings.Builder

	for i := 0; i < len(s); {
		switch {
		case isQuote(s[i]):
			end := quoteEnd(s, i)
			b.WriteString(s[i:end])
			i = end
		case lineComment(s, i):
			b.WriteByte(' ')
			i = lineCommentEnd(s, i)
		case blockComment(s, i):
			b.WriteByte(' ')
			i = blockCommentEnd(s, i)
		default:
			b.WriteByte(s[i])
			i++
		}
	}

	return b.String()
}

// keywordAt reports whether word appears at i as a whole keyword, case-insensitively, bounded by non-word bytes.
func keywordAt(s string, i int, word string) bool {
	if i+len(word) > len(s) || !strings.EqualFold(s[i:i+len(word)], word) {
		return false
	}

	if i > 0 && isWordByte(s[i-1]) {
		return false
	}

	end := i + len(word)

	return end >= len(s) || !isWordByte(s[end])
}

// isWordByte reports whether a byte can be part of a bare SQL identifier.
func isWordByte(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

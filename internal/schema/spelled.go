package schema

import (
	"strings"
	"unicode"
)

// identifiers returns every identifier a piece of engine SQL spells outside its string literals, unquoted.
func identifiers(text string) []string {
	var found []string

	for at := 0; at < len(text); {
		switch c := text[at]; {
		case c == '\'':
			at = pastLiteral(text, at)
		case c == '"' || c == '`':
			name, next := quotedIdentifier(text, at, c)
			found, at = append(found, name), next
		case c == '[':
			name, next := quotedIdentifier(text, at, ']')
			found, at = append(found, name), next
		case c == '_' || unicode.IsLetter(rune(c)):
			end := at + 1
			for end < len(text) && identifierByte(text[end]) {
				end++
			}

			if !typeOrFunction(text, at, end) {
				found = append(found, text[at:end])
			}

			at = end
		default:
			at++
		}
	}

	return found
}

// typeOrFunction reports a bare identifier a cast names as a type or a call names as a function, which is no column.
func typeOrFunction(text string, start, end int) bool {
	before := strings.TrimRight(text[:start], " \t\n\r")
	after := strings.TrimLeft(text[end:], " \t\n\r")

	return strings.HasSuffix(before, "::") || strings.HasPrefix(after, "(")
}

// identifierByte reports a byte that continues a bare identifier.
func identifierByte(c byte) bool {
	return c == '_' || c == '$' || unicode.IsLetter(rune(c)) || unicode.IsDigit(rune(c))
}

// pastLiteral returns the position after a string literal opening at the given quote, a doubled or backslashed quote staying inside.
func pastLiteral(text string, at int) int {
	for at++; at < len(text); at++ {
		switch {
		case text[at] == '\\':
			at++
		case text[at] == '\'' && at+1 < len(text) && text[at+1] == '\'':
			at++
		case text[at] == '\'':
			return at + 1
		}
	}

	return at
}

// quotedIdentifier returns a quoted identifier's name and the position after it, a doubled closing quote standing for one.
func quotedIdentifier(text string, at int, closing byte) (string, int) {
	if text[at] != '[' {
		closing = text[at]
	}

	var name strings.Builder

	for at++; at < len(text); at++ {
		if text[at] != closing {
			name.WriteByte(text[at])

			continue
		}

		if closing != ']' && at+1 < len(text) && text[at+1] == closing {
			name.WriteByte(closing)
			at++

			continue
		}

		return name.String(), at + 1
	}

	return name.String(), at
}

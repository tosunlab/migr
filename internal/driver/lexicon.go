package driver

// Lexicon is how a dialect quotes and comments, which is all a .sql migration is split into statements by.
type Lexicon struct {
	// EscapeStrings reports E'…' strings, in which a backslash escapes while a plain '…' stays standard.
	EscapeStrings bool
	// HashComments reports # opening a comment that runs to the end of its line.
	HashComments bool
	// Backticks reports `…` quoting an identifier, a doubled backtick standing for one.
	Backticks bool
	// DollarQuotes reports $tag$…$tag$ bodies, which is where a function's semicolons live.
	DollarQuotes bool
}

// StandardLexicon is the dialect of a driver that declares none: SQL's own quotes and comments, and dollar quoting.
var StandardLexicon = Lexicon{DollarQuotes: true}

// Lexer is a driver that says how its dialect quotes and comments.
type Lexer interface {
	// Lexicon returns the dialect this driver's SQL is written in.
	Lexicon() Lexicon
}

// LexiconOf returns the dialect a driver declares, and the standard one for a driver that declares none.
func LexiconOf(d Driver) Lexicon {
	if lexer, declares := d.(Lexer); declares {
		return lexer.Lexicon()
	}

	return StandardLexicon
}

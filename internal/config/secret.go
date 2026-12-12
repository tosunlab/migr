package config

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

// redactedMark replaces any credential removed from a rendered secret.
const redactedMark = "***"

// keywordForm matches a libpq keyword/value connection string, which opens with a keyword and an equals sign.
var keywordForm = regexp.MustCompile(`^\s*[A-Za-z_][A-Za-z0-9_]*\s*=`)

// passwordParams are query parameters and connection keywords whose values are credentials.
var passwordParams = []string{"password", "passwd", "pwd", "sslpassword"}

// Secret is a config string whose rendered forms hide embedded credentials.
type Secret string

// Reveal returns the unredacted value, for handing to a database driver.
func (s Secret) Reveal() string { return string(s) }

// String renders the secret with credentials replaced.
func (s Secret) String() string { return redact(string(s)) }

// MarshalYAML renders the redacted form.
func (s Secret) MarshalYAML() ([]byte, error) {
	return json.Marshal(s.String())
}

// MarshalJSON renders the redacted form.
func (s Secret) MarshalJSON() ([]byte, error) {
	return json.Marshal(s.String())
}

// redact removes credentials from a DSN in URL, keyword/value, or user:pass@host form.
func redact(dsn string) string {
	scheme := strings.Index(dsn, "://")

	switch {
	case dsn == "":
		return ""
	case scheme >= 0:
		if u, err := url.Parse(dsn); err == nil {
			return redactURL(u)
		}

		return redactUserInfo(dsn, scheme+len("://"))
	case keywordForm.MatchString(dsn):
		return redactKeywords(dsn)
	default:
		return redactUserInfo(dsn, 0)
	}
}

// redactURL masks the userinfo password and any credential query parameter.
func redactURL(u *url.URL) string {
	if u.User != nil {
		if _, hasPassword := u.User.Password(); hasPassword {
			u.User = url.UserPassword(u.User.Username(), redactedMark)
		}
	}

	q := u.Query()
	for _, key := range passwordParams {
		if q.Has(key) {
			q.Set(key, redactedMark)
		}
	}

	if len(q) > 0 {
		u.RawQuery = q.Encode()
	}

	return decodeRedactionMark(u.String())
}

// decodeRedactionMark undoes the percent-encoding url.URL applies to the mark.
func decodeRedactionMark(s string) string {
	return strings.ReplaceAll(s, url.QueryEscape(redactedMark), redactedMark)
}

// redactUserInfo masks a user:pass@ password, split as go-sql-driver/mysql splits it: the last @ before the last /, then the first colon.
func redactUserInfo(dsn string, from int) string {
	end := len(dsn)
	if slash := strings.LastIndexByte(dsn[from:], '/'); slash >= 0 {
		end = from + slash
	}

	at := strings.LastIndexByte(dsn[from:end], '@')
	if at < 0 {
		return dsn
	}

	colon := strings.IndexByte(dsn[from:from+at], ':')
	if colon < 0 {
		return dsn
	}

	return dsn[:from+colon+1] + redactedMark + dsn[from+at:]
}

// redactKeywords masks every credential value in a keyword/value string, and everything from a part it cannot read.
func redactKeywords(dsn string) string {
	var out strings.Builder

	for i := 0; i < len(dsn); {
		key, valueAt, ok := keywordAt(dsn, i)
		if !ok {
			out.WriteString(dsn[i:skipSpace(dsn, i)] + redactedMark)

			return out.String()
		}

		valueEnd := valueEndAt(dsn, valueAt)
		out.WriteString(dsn[i:valueAt])

		if isPasswordKey(key) {
			out.WriteString(redactedMark)
		} else {
			out.WriteString(dsn[valueAt:valueEnd])
		}

		i = valueEnd
	}

	return out.String()
}

// keywordAt reads the keyword starting at or after an offset, returning it and where its value starts.
func keywordAt(dsn string, from int) (string, int, bool) {
	start := skipSpace(dsn, from)
	if start == len(dsn) {
		return "", len(dsn), true
	}

	end := start
	for end < len(dsn) && dsn[end] != '=' && !isSpace(dsn[end]) {
		end++
	}

	equals := skipSpace(dsn, end)
	if end == start || equals == len(dsn) || dsn[equals] != '=' {
		return "", 0, false
	}

	return dsn[start:end], skipSpace(dsn, equals+1), true
}

// valueEndAt returns where a value starting at an offset ends: its closing quote, or the next space, with backslash escapes.
func valueEndAt(dsn string, at int) int {
	quoted := at < len(dsn) && dsn[at] == '\''
	i := at

	if quoted {
		i++
	}

	for i < len(dsn) {
		switch c := dsn[i]; {
		case c == '\\':
			i += 2
		case quoted && c == '\'':
			return i + 1
		case !quoted && isSpace(c):
			return i
		default:
			i++
		}
	}

	return len(dsn)
}

// skipSpace returns the first offset at or after from that is not whitespace.
func skipSpace(dsn string, from int) int {
	for from < len(dsn) && isSpace(dsn[from]) {
		from++
	}

	return from
}

// isSpace reports the whitespace libpq separates keywords and values with.
func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// isPasswordKey reports a keyword whose value is a credential.
func isPasswordKey(key string) bool {
	for _, name := range passwordParams {
		if strings.EqualFold(key, name) {
			return true
		}
	}

	return false
}

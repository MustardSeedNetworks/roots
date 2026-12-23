// SPDX-License-Identifier: BUSL-1.1

package redact

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// The credential vocabulary, the one matcher for attribute, map and header
// keys and for the name in a free-text name=value pair.
var (
	// substringWords are unambiguous: they name a credential wherever they
	// appear in the key once its separators are removed, so passwords,
	// dbPasswordHash, secretsFile, x_api_tokens, sessionid and dbpwd match. A
	// webhook URL carries its secret in the path (Slack, Teams).
	substringWords = []string{
		"password", "passwd", "passphrase", "passcode", "pwd", "secret", "token", "credential",
		"cookie", "session", "bearer", "community", "authorization", "jwt",
		"apikey", "accesskey", "privatekey", "webhook",
	}

	// wordOnly are ambiguous inside other words (spin, oauth, hotp): they
	// name a credential only as a whole word, singular or plural.
	wordOnly = []string{"pin", "otp", "auth"}

	// wordPairs name a credential as two adjacent words (license_key,
	// signingKey) or glued (licensekey). A bare "key" names nothing: cache and
	// config keys are logged everywhere. A client ID is a public identifier
	// (OAuth publishes it), and products log their own client IDs.
	wordPairs = [][2]string{
		{"license", "key"}, {"signing", "key"}, {"encryption", "key"},
		{"ssh", "key"}, {"master", "key"}, {"pan", "key"},
	}
	// exemptKeys contain a credential word but name no secret, so a support
	// bundle keeps their diagnostic value: an SNMPv3 auth_protocol is an
	// algorithm (sha), and password_env names the variable a password is read
	// from, not the password. Matched whole, separators removed.
	exemptKeys = []string{"authprotocol", "passwordenv"}
)

// Key reports whether a log attribute, map or header key names a secret:
// user_password, session_id, X-Api-Token, apiKey, userPin. The key is split
// into words at punctuation and camelCase boundaries; ping, spinner and author
// name nothing secret.
func Key(key string) bool { return std.Key(key) }

// Key is [Key] with the redactor's extra names.
func (r *Redactor) Key(key string) bool {
	return r.keyMatches(key, "")
}

// keyMatches is [Redactor.Key] with one built-in substring word left out.
func (r *Redactor) keyMatches(key, except string) bool {
	words := splitWords(key)
	joined := strings.Join(words, "")
	if slices.Contains(exemptKeys, joined) {
		return false
	}
	for _, w := range substringWords {
		if w != except && strings.Contains(joined, w) {
			return true
		}
	}
	if containsAny(joined, r.names) {
		return true
	}
	for _, p := range wordPairs {
		if strings.Contains(joined, p[0]+p[1]) {
			return true
		}
	}
	for _, w := range words {
		if slices.Contains(wordOnly, w) || slices.Contains(wordOnly, strings.TrimSuffix(w, "s")) {
			return true
		}
	}
	return false
}

// splitWords lowercases key and splits it at every non-alphanumeric rune and
// camelCase boundary, keeping an acronym whole: APIKey is api, key.
func splitWords(key string) []string {
	var words []string
	var cur []rune
	runes := []rune(key)
	flush := func() {
		if len(cur) > 0 {
			words = append(words, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if unicode.IsUpper(r) && i > 0 {
			prev := runes[i-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return words
}

var (
	// assignedName is a name, an optional closing quote (JSON) and a
	// separator: the start of a name=value, name: value or "name": value pair.
	// [Key] decides whether the name is a credential's.
	assignedName = regexp.MustCompile(`([A-Za-z0-9_.-]+)("?\s*[:=]\s*)`)

	// assignedValue is the value after the separator: a double- or
	// single-quoted string, or a bare run that ends only at whitespace or &
	// (a query string).
	assignedValue = regexp.MustCompile(`^(?:"(?:[^"\\]|\\.)*"|'[^']*'|[^\s&]+)`)
)

// credentialName reports whether s[start:end], the name of a pair, names a
// credential. Only its last dot-separated part is judged, so a host
// (auth.example.com:8443) is not a name but snmp.community is, and a name
// that ends a path (/etc/niac/tokens.json: no such file) is a file, not a
// credential. "session" alone does not make a name a credential's here:
// error text says "persist sessions: disk full" about a simulation or login
// session far more often than it quotes a session ID, which a structured
// attribute (session_id) still hides.
func (r *Redactor) credentialName(s string, start, end int) bool {
	if start > 0 && (s[start-1] == '/' || s[start-1] == '\\') {
		return false
	}
	name := s[start:end]
	return r.keyMatches(name[strings.LastIndexByte(name, '.')+1:], "session")
}

// opensBlock reports a name whose value, found on a later line, is not a
// scalar but the start of a nested YAML block: a sequence item (- ...) or a
// mapping key (key: ...). Masking it would corrupt the document, and the
// block's own credential-named keys are still found and masked on their own.
// On the same line only a lone bracket opens a block, one of indented JSON.
func opensBlock(separator, value string) bool {
	if value == "{" || value == "[" {
		return true
	}
	if !strings.Contains(separator, "\n") {
		return false
	}
	return value == "-" || strings.HasSuffix(value, ":")
}

// switchValue is a whole value that is only on, off or absent, which cannot hold
// a secret, with what follows it in JSON.
var switchValue = regexp.MustCompile(`^(?:true|false|null)[,}\]]*$`)

// replaceAssigned masks the value of every pair whose name is a credential's,
// keeping the name, the separator and the value's quotes. A pair whose name
// is not a credential's is skipped without consuming its value, so the
// credential in user=bob,password=x is still found.
func (r *Redactor) replaceAssigned(s string) string {
	var b strings.Builder
	last := 0
	for _, m := range assignedName.FindAllStringSubmatchIndex(s, -1) {
		if m[0] < last || !r.credentialName(s, m[2], m[3]) {
			continue
		}
		valueStart := m[1]
		loc := assignedValue.FindStringIndex(s[valueStart:])
		if loc == nil {
			continue
		}
		valueEnd := valueStart + loc[1]
		if opensBlock(s[m[4]:m[5]], s[valueStart:valueEnd]) || switchValue.MatchString(s[valueStart:valueEnd]) {
			continue
		}
		if schemeAlreadyRedacted(s[valueStart:valueEnd], s[valueEnd:]) {
			continue
		}
		b.WriteString(s[last:valueStart])
		if q := s[valueStart]; q == '"' || q == '\'' {
			b.WriteByte(q)
			b.WriteString(Placeholder)
			b.WriteByte(q)
		} else {
			b.WriteString(Placeholder)
		}
		last = valueEnd
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

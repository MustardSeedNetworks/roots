// Package shellquote writes a path into a command that someone copies.
package shellquote

import "strings"

// Quote quotes s for a POSIX shell only when it needs it, so an ordinary path reads
// as an operator would type it ("Application Support" has a space).
func Quote(s string) string {
	plain := s != "" && strings.IndexFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("/._-+:@", r)
	}) < 0
	if plain {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

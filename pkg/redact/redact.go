// SPDX-License-Identifier: BUSL-1.1

// Package redact removes secrets from what a product logs: credentials in free
// text, secret values the caller knows, sensitive HTTP headers and attribute
// keys. [NewHandler] applies it to every slog record, so a product wires it once
// under its sinks and callers log values without scrubbing them first.
//
// A redacted value becomes [Placeholder]. The name it was given stays, so
// "password=hunter2" logs as "password=[REDACTED]" and a reader still sees
// which field was removed.
//
// Redaction is idempotent: text that already passed through it comes back
// unchanged, because a cause scrubbed for one log line is often logged again by
// the handler.
package redact

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Placeholder replaces every removed value. It is one fixed string rather than
// a length-preserving mask, so a reader sees that a value was removed rather
// than obscured.
const Placeholder = "[REDACTED]"

var (
	// spoken is a credential named in prose: "password hunter2".
	spoken = regexp.MustCompile(`(?i)\b(token|community|password|passphrase|secret|api[_-]?key)(\s+)[^\s,;:]+`)

	// bearer is an Authorization Bearer scheme and its token68 credential.
	bearer = regexp.MustCompile(`(?i)\b(bearer)\s+[A-Za-z0-9._~+/=-]+`)

	// basic is an HTTP Basic scheme followed by something base64-shaped;
	// basicCredential decides whether it is one.
	basic = regexp.MustCompile(`(?i)\b(basic)\s+([A-Za-z0-9+/]+={0,2})`)

	// authority is a URL's scheme and authority, up to the path, query,
	// fragment, whitespace or the end of a JSON string.
	authority = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s/?#"\\]+`)

	// rawUserinfo is a user name and a password that holds a /, ? or # it should
	// have escaped. What follows the colon is no port, so it is no host either.
	rawUserinfo = regexp.MustCompile(
		`(://)[^\s/?#"\\\[@]*:[0-9]*[^\s/?#"\\@0-9][^\s/?#"\\@]*[/?#][^\s"\\]*@`)

	// encodedUserinfo is the user name and password of a URL that is itself
	// percent-encoded, as in another one's query.
	encodedUserinfo = regexp.MustCompile(`(?i)(%3A%2F%2F)(?:[^\s/?#&"'%]|%(?:[0145-9a-f][0-9a-f]|2[0-24-9a-e]|3[0-9a-e]))+(%40)`)

	// queryParameter is one parameter of a URL, whose & JSON writes as \u0026.
	queryParameter = regexp.MustCompile(`((?:[?&](?:amp;)?|\\u0026)([\w.-]+)=)[^\s&#"'\\]+`)

	// queryCredential names the parameters that carry a credential under a name
	// too common to be one elsewhere.
	queryCredential = regexp.MustCompile(`(?i)^(?:key|sig|signature|code|x-amz-signature|x-goog-signature)$`)

	// privateKeyBlock is a PEM private key of any type, to the END line or,
	// when the text was cut short, to the end of the text.
	privateKeyBlock = regexp.MustCompile(
		`-----BEGIN[ A-Z0-9]*PRIVATE KEY-----(?s:.*?)(?:-----END[ A-Z0-9]*PRIVATE KEY-----|$)`)

	shapes = []*regexp.Regexp{
		// JSON Web Tokens.
		regexp.MustCompile(`eyJ[A-Za-z0-9_-]*\.eyJ[A-Za-z0-9_-]*\.[A-Za-z0-9_-]*`),
		// Licence keys as pkg/license issues them.
		regexp.MustCompile(`MSN1\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`),
		// Password hashes in PHC form (argon2, bcrypt): offline-crackable.
		regexp.MustCompile(`\$(?:argon2(?:id|i|d)|2[abxy])\$[^\s"']+`),
		// Setup codes and recovery tokens as pkg/setupcode writes them, and in
		// its first-run link.
		regexp.MustCompile(`\b[2-9A-HJ-NP-Z]{5}(?:-[2-9A-HJ-NP-Z]{5}){3}\b`),
		regexp.MustCompile(`/setup#code=[0-9A-Za-z-]+`),
		// AWS access key IDs, long-lived and temporary.
		regexp.MustCompile(`(?:AKIA|ASIA)[0-9A-Z]{16}`),
		// GitHub and GitLab tokens.
		regexp.MustCompile(`gh[pousr]_[A-Za-z0-9_]{36,}`),
		regexp.MustCompile(`github_pat_[A-Za-z0-9_]{22,}`),
		regexp.MustCompile(`glpat-[A-Za-z0-9_-]{20,}`),
		// US Social Security numbers.
		regexp.MustCompile(`\b\d{3}-\d{2}-\d{4}\b`),
		// Email addresses.
		regexp.MustCompile(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`),
	}
)

// String removes credentials from free text: bearer and basic credentials,
// the user name and password in a URL, a value assigned to a credential name (key=value,
// key: value, "key": "value"), private keys, licence keys, setup codes, password hashes,
// JWTs, cloud and forge tokens, Social Security numbers, email addresses and
// payment card numbers.
//
// A password in a URL that holds a /, ? or # must be escaped. Where it is not,
// it is found only after a user name, and only if it does not start with digits
// up to that character: "https://h:80/a@b" is an address without one.
func String(s string) string { return std.String(s) }

// String is [String] with the redactor's extra names and shapes.
func (r *Redactor) String(s string) string {
	s = bearer.ReplaceAllString(s, "${1} "+Placeholder)
	s = basic.ReplaceAllStringFunc(s, func(m string) string {
		parts := basic.FindStringSubmatch(m)
		if !basicCredential(parts[2]) {
			return m
		}
		return parts[1] + " " + Placeholder
	})
	s = rawUserinfo.ReplaceAllString(s, "${1}"+Placeholder+"@")
	s = authority.ReplaceAllStringFunc(s, redactUserinfo)
	s = encodedUserinfo.ReplaceAllString(s, "${1}"+Placeholder+"${2}")
	s = queryParameter.ReplaceAllStringFunc(s, func(m string) string {
		parts := queryParameter.FindStringSubmatch(m)
		if !queryCredential.MatchString(parts[2]) && !r.Key(parts[2]) {
			return m
		}
		return parts[1] + Placeholder
	})
	// A private key block goes first and whole: after "key:" it must not
	// lose only its BEGIN line to the name=value rule. The other shapes come
	// after the pairs, so one (an email, a host) cannot swallow the name of a
	// pair that follows it.
	s = privateKeyBlock.ReplaceAllString(s, Placeholder)
	s = r.replaceAssigned(s)
	for _, shape := range r.shapes {
		s = shape.ReplaceAllString(s, Placeholder)
	}
	for _, shape := range shapes {
		s = shape.ReplaceAllString(s, Placeholder)
	}
	return redactCards(s)
}

// Cause is [String] for the text of an error about to be logged: it also
// removes a credential named in prose ("community public refused"), which
// error messages carry and ordinary log messages ("token refresh failed") must
// keep. It is the scrubber for apierr.Resolver.
func Cause(s string) string { return std.Cause(s) }

// Cause is [Cause] with the redactor's extra names.
func (r *Redactor) Cause(s string) string {
	return spoken.ReplaceAllString(r.String(s), "${1}${2}"+Placeholder)
}

// NotAnAddress is what [Address] returns for a web address that it cannot take
// apart for certain.
const NotAnAddress = "(an address that is not valid)"

// Address returns a web address without its user name, its password, the values
// in its query and its fragment, for a log line, an error or an answer that says
// which address is in use. A path stays: where that is a credential, as in a
// webhook's, name the host alone. One that may hold a password in the wrong
// place becomes [NotAnAddress], and text that is no web address stays.
func Address(address string) string {
	if !strings.Contains(address, "://") {
		return address
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return NotAnAddress
	}
	shown := u.Scheme + "://" + u.Host + u.EscapedPath()
	// A password with a raw /, ? or # ends the host too early.
	if u.User == nil && strings.Contains(address, "@") {
		return NotAnAddress
	}
	if u.RawQuery == "" {
		return shown
	}
	parameters := strings.Split(u.RawQuery, "&")
	for i, parameter := range parameters {
		name, _, named := strings.Cut(parameter, "=")
		parameters[i] = Placeholder
		if named {
			parameters[i] = name + "=" + Placeholder
		}
	}
	return shown + "?" + strings.Join(parameters, "&")
}

// redactUserinfo replaces the user name and the password in a URL's authority. A
// token stands in either.
func redactUserinfo(auth string) string {
	start, at := userinfo(auth)
	if at < start {
		return auth
	}
	return auth[:start] + Placeholder + auth[at:]
}

// userinfo returns where the user name in a URL's authority starts and the '@'
// that ends the password: the last one, so a password that holds '@' is found
// whole. Without an '@' the second is start-1.
func userinfo(auth string) (int, int) {
	start := strings.Index(auth, "://") + len("://")
	return start, start + strings.LastIndexByte(auth[start:], '@')
}

// schemeAlreadyRedacted reports whether an assigned value is an
// authorization scheme whose credential [String] already removed
// (Authorization: Bearer [REDACTED]), so the scheme can stay.
func schemeAlreadyRedacted(value, rest string) bool {
	return (strings.EqualFold(value, "bearer") || strings.EqualFold(value, "basic")) &&
		strings.HasPrefix(rest, " "+Placeholder)
}

// basicCredential reports whether token is an HTTP Basic credential: base64
// of "user:password". The check keeps "basic connectivity" readable.
func basicCredential(token string) bool {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		if decoded, err := enc.DecodeString(token); err == nil {
			return strings.ContainsRune(string(decoded), ':')
		}
	}
	return false
}

// sensitiveHeaders are the request and response headers whose value is never
// logged: credentials, and client addresses a proxy forwards, which are
// personal data and spoofable.
var sensitiveHeaders = map[string]bool{
	"authorization":       true,
	"proxy-authorization": true,
	"cookie":              true,
	"set-cookie":          true,
	"x-api-key":           true,
	"api-key":             true,
	"apikey":              true,
	"x-auth-token":        true,
	"x-access-token":      true,
	"x-refresh-token":     true,
	"x-session-token":     true,
	"x-oauth-token":       true,
	"x-csrf-token":        true,
	"x-xsrf-token":        true,
	"x-client-id":         true,
	"x-client-secret":     true,
	"x-forwarded-for":     true,
	"x-real-ip":           true,
	"x-client-ip":         true,
	"x-cluster-client-ip": true,
	"cf-connecting-ip":    true,
	"true-client-ip":      true,
	"forwarded":           true,
}

// Headers returns h flattened for logging, the value of each sensitive header
// (the list above, or any name [Key] matches) replaced by [Placeholder] and
// every other value passed through [String].
func Headers(h http.Header) map[string]string { return std.Headers(h) }

// Headers is [Headers] with the redactor's extra names.
func (r *Redactor) Headers(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for name, values := range h {
		if sensitiveHeaders[strings.ToLower(name)] || r.Key(name) {
			out[name] = Placeholder
			continue
		}
		out[name] = r.String(strings.Join(values, ", "))
	}
	return out
}

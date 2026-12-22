// SPDX-License-Identifier: BUSL-1.1

package redact

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
)

// minRemovedLen is the shortest removed value JSON reports. A shorter one
// ("on", "1") would rewrite unrelated words when the caller scrubs free text
// of it with [Values]; it is still removed from the document by key.
const minRemovedLen = 4

var (
	// endpointWords name a setting whose URL is itself the credential: a
	// webhook or receiver carries its token in the path or the query.
	endpointWords = []string{"webhook", "receiver", "notification"}

	// queryWords name a query parameter that carries a credential, beyond
	// [Redactor.Key]. They match inside a name (api_key, X-Amz-Signature):
	// losing a harmless parameter costs less than keeping a signed one.
	queryWords = []string{"key", "sig", "auth", "code"}
)

// JSON returns the JSON document data with every string under a secret key
// replaced by [Placeholder] and every other string passed through
// [Redactor.String] (a number under a secret key is replaced too), together
// with the values it replaced by key, sorted and
// without repeats, so free text elsewhere (a log tail) can be scrubbed of the
// same strings with [Values].
//
// secret is the product's key policy, applied to each object key and
// inherited by the arrays and objects under it; nil uses the redactor's own
// vocabulary ([Redactor.Key] and its value-key names). A policy that reports
// every key secret removes every string, for a file whose fields are all
// credentials.
//
// URLs are taken apart whatever the policy says. One under a key naming a
// webhook, receiver or notification, or anywhere below such a key, is replaced
// whole. Any other loses its userinfo password (or a userinfo with no
// password, which is a token) and the values of credential-named query
// parameters. The parts are reported too, since a log line may quote the token
// without the URL.
//
// An unset value (an empty string or null) stays unset:
// a placeholder there would claim a credential exists where none does.
// Numbers keep their exact text, and the output is indented.
func (r *Redactor) JSON(data []byte, secret func(key string) bool) ([]byte, []string, error) {
	if secret == nil {
		secret = r.valueKey
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var doc any
	if err := decoder.Decode(&doc); err != nil {
		return nil, nil, fmt.Errorf("redact: decode JSON: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, errors.New("redact: decode JSON: data after the document")
	}
	var removed []string
	doc = r.walkJSON(doc, jsonContext{secret: secret, removed: &removed})
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(doc); err != nil {
		return nil, nil, fmt.Errorf("redact: encode JSON: %w", err)
	}
	slices.Sort(removed)
	return out.Bytes(), slices.Compact(removed), nil
}

// jsonContext is what a value inherits from the keys above it.
type jsonContext struct {
	secret      func(key string) bool
	removed     *[]string
	underSecret bool
	// endpoint is set below a key in endpointWords.
	endpoint bool
}

func (c jsonContext) below(key string) jsonContext {
	c.underSecret = c.underSecret || c.secret(key)
	c.endpoint = c.endpoint || containsAny(strings.Join(splitWords(key), ""), endpointWords)
	return c
}

func (c jsonContext) remove(value string) {
	if len(value) >= minRemovedLen {
		*c.removed = append(*c.removed, value)
	}
}

func (r *Redactor) walkJSON(v any, c jsonContext) any {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			t[k] = r.walkJSON(child, c.below(k))
		}
		return t
	case []any:
		for i, child := range t {
			t[i] = r.walkJSON(child, c)
		}
		return t
	case string:
		if t == "" {
			return t
		}
		return r.jsonString(t, c)
	case json.Number:
		if c.underSecret {
			c.remove(t.String())
			return Placeholder
		}
		return t
	default:
		return v
	}
}

func (r *Redactor) jsonString(s string, c jsonContext) string {
	u, isURL := parseURL(s)
	switch {
	case isURL && (c.underSecret || c.endpoint):
		c.remove(s)
		c.remove(u.Path[strings.LastIndexByte(u.Path, '/')+1:])
		if u.User != nil {
			c.remove(userinfoSecret(u.User))
		}
		for _, values := range u.Query() {
			for _, value := range values {
				c.remove(value)
			}
		}
		return Placeholder
	case c.underSecret:
		c.remove(s)
		return Placeholder
	case isURL:
		return r.String(r.jsonURL(s, u, c))
	default:
		return r.String(s)
	}
}

// jsonURL removes the credential parts of a URL and keeps the rest readable.
// One that carries none comes back as it was written.
func (r *Redactor) jsonURL(raw string, u *url.URL, c jsonContext) string {
	changed := false
	if u.User != nil {
		c.remove(userinfoSecret(u.User))
		if _, has := u.User.Password(); has {
			u.User = url.UserPassword(u.User.Username(), Placeholder)
		} else {
			u.User = url.User(Placeholder)
		}
		changed = true
	}
	query := u.Query()
	for name, values := range query {
		if !r.Key(name) && !containsAny(strings.ToLower(name), queryWords) {
			continue
		}
		for i, value := range values {
			if value == "" {
				continue
			}
			c.remove(value)
			values[i] = Placeholder
			changed = true
		}
	}
	if !changed {
		return raw
	}
	u.RawQuery = query.Encode()
	return strings.ReplaceAll(u.String(), url.QueryEscape(Placeholder), Placeholder)
}

// userinfoSecret is the password, or the user name of a userinfo without one.
func userinfoSecret(user *url.Userinfo) string {
	if password, has := user.Password(); has {
		return password
	}
	return user.Username()
}

func parseURL(s string) (*url.URL, bool) {
	if !strings.Contains(s, "://") {
		return nil, false
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, false
	}
	return u, true
}

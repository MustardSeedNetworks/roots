// SPDX-License-Identifier: BUSL-1.1

package redact

import (
	"regexp"
	"slices"
	"strings"
)

// Options adds a product's own names and shapes to the built-in credential
// vocabulary. A name matches anywhere in a key once the key's separators and case are
// removed, the way the built-in unambiguous words (password, token) do, so
// "receiver" matches receiver_url and alertReceiver.
type Options struct {
	// Names are credential names everywhere: attribute, map and header keys,
	// and the name of a free-text name=value pair.
	Names []string
	// ValueKeyNames are credential names only for keys inside a logged value
	// (a map, a struct's fields), not for the attribute's own key: a product
	// whose maps carry signing keys can hide every "key" field there without
	// hiding the config or cache key it logs as an attribute.
	ValueKeyNames []string
	// Shapes find the credentials the product makes, such as its API tokens, by
	// how they look, wherever they stand in text. The product keeps only their
	// hashes, so nobody can look for them by value.
	Shapes []*regexp.Regexp
}

// Redactor is the redaction mechanism with a product's extra names and shapes. The
// package-level functions are a Redactor with none; a product with names of
// its own makes one with [New] and uses its methods and [Redactor.NewHandler].
type Redactor struct {
	names         []string
	valueKeyNames []string
	shapes        []*regexp.Regexp
}

// std is the redactor the package-level functions use.
var std = &Redactor{}

// New returns a redactor that treats opts' names as credential names, and what
// has one of its shapes as a credential, on top of the built-in vocabulary. It
// never removes less than the package-level functions.
func New(opts Options) *Redactor {
	return &Redactor{
		names: normalize(opts.Names), valueKeyNames: normalize(opts.ValueKeyNames), shapes: slices.Clone(opts.Shapes),
	}
}

// valueKey reports whether a key inside a logged value names a secret.
func (r *Redactor) valueKey(key string) bool {
	return r.Key(key) || containsAny(strings.Join(splitWords(key), ""), r.valueKeyNames)
}

// normalize lowercases names and removes their separators, the form keys are
// compared in.
func normalize(names []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		if w := strings.Join(splitWords(n), ""); w != "" {
			out = append(out, w)
		}
	}
	return out
}

func containsAny(joined string, names []string) bool {
	for _, n := range names {
		if strings.Contains(joined, n) {
			return true
		}
	}
	return false
}

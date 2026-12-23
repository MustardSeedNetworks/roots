// SPDX-License-Identifier: BUSL-1.1

package route

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"slices"
)

// MaxBufferedBody is the largest body cap a state-changing Auth route may have
// without [Route.SelfRecheck]: the registrar holds such a body in memory while
// it checks the caller again.
const MaxBufferedBody = 1 << 20

type admissionKey struct{}

// admission is what checking a request's caller again takes: the context the
// request had before Auth, so nothing the first check stored is reused, and
// the route's AuthAgain and Scope.
type admission struct {
	before context.Context
	again  Middleware
}

// admit wraps auth so that the request also carries its admission.
func admit(auth, again Middleware, next http.Handler) http.Handler {
	admitted := auth(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := admission{before: r.Context(), again: again}
		admitted.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), admissionKey{}, a)))
	})
}

// recheckAfterBody reads a state-changing request's body, already capped, then
// runs again in front of next. A read that fails, the cap included, is
// replayed to next, which answers it as if it had read the body itself.
func recheckAfterBody(again Middleware, next http.Handler) http.HandlerFunc {
	checked := again(next)
	return func(w http.ResponseWriter, r *http.Request) {
		// NoBody and not the length: an HTTP/2 request may declare 0 and stay
		// open.
		if !changesState(r.Method) || r.Body == http.NoBody {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		var replay io.Reader = bytes.NewReader(body)
		if err != nil {
			replay = io.MultiReader(replay, failingReader{err})
		}
		a, _ := r.Context().Value(admissionKey{}).(admission)
		r = r.WithContext(a.before)
		r.Body = struct {
			io.Reader
			io.Closer
		}{replay, r.Body}
		checked.ServeHTTP(w, r)
	}
}

// Recheck runs [Config].AuthAgain and the route's Scope, for the handler of a
// [Route.SelfRecheck] route: call it once the body has been read and before
// anything is changed. When it returns false the refusal has been written and
// the handler must return. It panics on a request that did not come through an
// Auth route, where there is no check to run.
func Recheck(w http.ResponseWriter, r *http.Request) bool {
	a, found := r.Context().Value(admissionKey{}).(admission)
	if !found {
		panic("route: Recheck called outside an Auth route")
	}
	passed := false
	probe := r.WithContext(a.before)
	probe.Body = http.NoBody
	a.again(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { passed = true })).ServeHTTP(w, probe)
	return passed
}

type failingReader struct{ err error }

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }

// mayChangeState reports whether a route declared with methods can take a
// state-changing request; one without any takes every method.
func mayChangeState(methods []string) bool {
	return len(methods) == 0 || slices.ContainsFunc(methods, changesState)
}

func changesState(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	default:
		return true
	}
}

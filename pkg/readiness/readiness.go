// SPDX-License-Identifier: BUSL-1.1

// Package readiness is the host-readiness contract the first-run wizard and
// Settings show: each product reports what its host still needs before the
// product can do its job, and the page shows one row per item with the one
// action that resolves it. The mechanism and wire shape live here; which
// items a product reports, and their copy, are product policy.
//
// An item is in one of four states:
//   - ready: nothing to do.
//   - missing: something the installer should have done is absent; the
//     action names it, since only a reinstall or an administrator fixes it.
//   - approve: the product can do it itself once an administrator approves;
//     the page calls the product's existing step-up-guarded REST route or
//     Connect procedure.
//   - consent: only the operating system's user can grant it (macOS Location,
//     Windows Location); the action carries the host OS's steps, and a deep
//     link into its settings when the browser runs on the same host.
package readiness

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
)

// State is an item's state.
type State string

const (
	StateReady   State = "ready"
	StateMissing State = "missing"
	StateApprove State = "approve"
	StateConsent State = "consent"
)

// Item is one row of the readiness report.
type Item struct {
	ID     string  `json:"id"`
	State  State   `json:"state"`
	Title  string  `json:"title"`
	Detail string  `json:"detail,omitempty"`
	Action *Action `json:"action,omitempty"`
}

// Action resolves an item. Exactly the fields of its item's state are set:
// one of Route or Procedure for approve; OS, Steps and optionally DeepLink
// for consent; Installer for missing. A ready item has none.
type Action struct {
	// Route is the product's step-up-guarded REST route the page posts to.
	Route string `json:"route,omitempty"`
	// Procedure is the product's step-up-guarded Connect procedure, as its
	// path "/pkg.Service/Method"; the product's adapter decides how to call it.
	Procedure string `json:"procedure,omitempty"`
	// OS is the daemon host's operating system, as runtime.GOOS names it.
	OS string `json:"os,omitempty"`
	// Steps are what the host's user does to grant consent, in order.
	Steps []string `json:"steps,omitempty"`
	// DeepLink opens the OS settings pane; sent only to a browser on the
	// daemon's host, where it can open.
	DeepLink string `json:"deepLink,omitempty"`
	// Installer names what the installer should have done.
	Installer string `json:"installer,omitempty"`
}

// Ready is an item with nothing to do.
func Ready(id, title, detail string) Item {
	return Item{ID: id, State: StateReady, Title: title, Detail: detail}
}

// Missing is an item the installer should have provided.
func Missing(id, title, detail, installer string) Item {
	return Item{ID: id, State: StateMissing, Title: title, Detail: detail, Action: &Action{Installer: installer}}
}

// Approve is an item an administrator approves through a REST route.
func Approve(id, title, detail, route string) Item {
	return Item{ID: id, State: StateApprove, Title: title, Detail: detail, Action: &Action{Route: route}}
}

// ApproveProcedure is an item an administrator approves through a Connect
// procedure, given as its path "/pkg.Service/Method".
func ApproveProcedure(id, title, detail, procedure string) Item {
	return Item{ID: id, State: StateApprove, Title: title, Detail: detail, Action: &Action{Procedure: procedure}}
}

// Consent is an item only the host's user can grant, on goos, by following
// steps; deepLink may be empty.
func Consent(id, title, detail, goos string, steps []string, deepLink string) Item {
	return Item{
		ID: id, State: StateConsent, Title: title, Detail: detail,
		Action: &Action{OS: goos, Steps: steps, DeepLink: deepLink},
	}
}

// deepLinkSchemes are the OS settings schemes a deep link may use, so a
// report can never send the page to an arbitrary URL.
var deepLinkSchemes = []string{"x-apple.systempreferences:", "ms-settings:"}

// procedurePath is a Connect procedure path: a package-qualified service and
// a method. The dot the service needs keeps a REST route from passing as one.
var procedurePath = regexp.MustCompile(`^/[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)+/[A-Za-z_][A-Za-z0-9_]*$`)

// ErrItem means an item does not follow the contract.
var ErrItem = errors.New("readiness: invalid item")

// Validate checks that the item's action matches its state.
func (it Item) Validate() error {
	bad := func(why string) error { return fmt.Errorf("%w %q: %s", ErrItem, it.ID, why) }
	if it.ID == "" || it.Title == "" {
		return bad("id and title are required")
	}
	a := Action{}
	if it.Action != nil {
		a = *it.Action
	}
	switch it.State {
	case StateReady:
		if it.Action != nil {
			return bad("a ready item has no action")
		}
	case StateMissing:
		if a.Installer == "" || a.Route != "" || a.Procedure != "" || a.OS != "" || len(a.Steps) > 0 || a.DeepLink != "" {
			return bad("a missing item names only what the installer should have done")
		}
	case StateApprove:
		if a.Installer != "" || a.OS != "" || len(a.Steps) > 0 || a.DeepLink != "" {
			return bad("an approve item carries only the product's route or procedure")
		}
		switch {
		case a.Route != "" && a.Procedure != "":
			return bad("an approve item carries a route or a procedure, not both")
		case a.Route != "":
			if !strings.HasPrefix(a.Route, "/api/") {
				return bad("an approve route must be under /api/")
			}
		case a.Procedure != "":
			if !procedurePath.MatchString(a.Procedure) {
				return bad("an approve procedure must be a Connect path /pkg.Service/Method")
			}
		default:
			return bad("an approve item needs a route or a procedure")
		}
	case StateConsent:
		if a.OS == "" || len(a.Steps) == 0 || a.Route != "" || a.Procedure != "" || a.Installer != "" {
			return bad("a consent item carries the host OS and its steps")
		}
		if a.DeepLink != "" && !hasDeepLinkScheme(a.DeepLink) {
			return bad("a deep link must open the OS settings")
		}
	default:
		return bad("unknown state " + string(it.State))
	}
	return nil
}

func hasDeepLinkScheme(link string) bool {
	for _, s := range deepLinkSchemes {
		if strings.HasPrefix(link, s) {
			return true
		}
	}
	return false
}

// Report is the body of a product's readiness route.
type Report struct {
	// Ready is true when every item is.
	Ready bool   `json:"ready"`
	Items []Item `json:"items"`
}

// New validates items and builds their report.
func New(items ...Item) (Report, error) {
	r := Report{Ready: true, Items: make([]Item, 0, len(items))}
	seen := make(map[string]bool, len(items))
	for _, it := range items {
		if err := it.Validate(); err != nil {
			return Report{}, err
		}
		if seen[it.ID] {
			return Report{}, fmt.Errorf("%w %q: duplicate id", ErrItem, it.ID)
		}
		seen[it.ID] = true
		r.Ready = r.Ready && it.State == StateReady
		r.Items = append(r.Items, it)
	}
	return r, nil
}

// For returns the report as req's browser should see it: deep links are kept
// only when the request comes from the daemon's own host, the one place the
// OS settings they open are the right ones.
func (r Report) For(req *http.Request) Report {
	if sameHost(req) {
		return r
	}
	out := Report{Ready: r.Ready, Items: make([]Item, len(r.Items))}
	for i, it := range r.Items {
		if it.Action != nil && it.Action.DeepLink != "" {
			a := *it.Action
			a.DeepLink = ""
			it.Action = &a
		}
		out.Items[i] = it
	}
	return out
}

func sameHost(req *http.Request) bool {
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

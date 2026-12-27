// SPDX-License-Identifier: BUSL-1.1

package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

// SiblingsPath is where every product serves [Directory.Handler].
const SiblingsPath = "/api/v1/fleet/siblings"

// SiblingsTTL is how long a [Directory] reuses an answer for one host. A
// product that stops drops out of its siblings' switchers within this long.
const SiblingsTTL = 30 * time.Second

// Directory finds the other fleet products running beside one product.
type Directory struct {
	self string
	now  func() time.Time
	find func(ctx context.Context, p Product, host string) (Instance, error)

	mu    sync.Mutex
	cache map[string]listing
}

type listing struct {
	siblings []Instance
	at       time.Time
}

// NewDirectory returns the directory for product self, a fleet table name.
func NewDirectory(self string) (*Directory, error) {
	if _, ok := Lookup(self); !ok {
		return nil, fmt.Errorf("fleet: unknown product %q", self)
	}
	return &Directory{
		self: self,
		now:  time.Now,
		find: func(ctx context.Context, p Product, host string) (Instance, error) {
			roots, err := systemRoots()
			if err != nil {
				return Instance{}, err
			}
			return find(ctx, newProbeClient(roots), host, p, p.Ports())
		},
		cache: map[string]listing{},
	}, nil
}

// Siblings returns every other fleet product answering on host, in table
// order. host is the address a request arrived on, not loopback: a sibling
// listed that way is reachable on the interface the browser is using, and one
// bound only to loopback is listed only when the browser is local. A sibling
// whose certificate this machine does not trust is left out: the browser
// would warn on its link, and the probe cannot tell which product it is. A loopback
// host stands for both families, since a browser on "localhost" may arrive on
// ::1 while a sibling listens on 127.0.0.1 only. The answer for a host is
// reused for [SiblingsTTL].
func (d *Directory) Siblings(ctx context.Context, host string) ([]Instance, error) {
	addr, err := hostAddr(host)
	if err != nil {
		return nil, err
	}
	key, hosts := addr.String(), []string{addr.String()}
	if addr.IsLoopback() {
		key, hosts = "loopback", []string{"127.0.0.1", "::1"}
	}
	// Held across the probe so concurrent page loads share one round of
	// probes; a round is bounded by ProbeTimeout.
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	if l, ok := d.cache[key]; ok && now.Sub(l.at) < SiblingsTTL {
		return l.siblings, nil
	}

	others := make([]Product, 0, len(table)-1)
	for _, p := range table {
		if p.Name != d.self {
			others = append(others, p)
		}
	}
	found := make([]Instance, len(others))
	errs := make([]error, len(others))
	var wg sync.WaitGroup
	for i, p := range others {
		wg.Go(func() { found[i], errs[i] = d.findOn(ctx, p, hosts) })
	}
	wg.Wait()

	siblings := make([]Instance, 0, len(others))
	for i, err := range errs {
		switch {
		case err == nil:
			siblings = append(siblings, found[i])
		case !errors.Is(err, ErrNotRunning) && !errors.Is(err, ErrUnverified):
			return nil, err
		}
	}
	for h, l := range d.cache {
		if now.Sub(l.at) >= SiblingsTTL {
			delete(d.cache, h)
		}
	}
	d.cache[key] = listing{siblings: siblings, at: now}
	return siblings, nil
}

// findOn finds p on any of hosts, probed together; the earlier host wins.
func (d *Directory) findOn(ctx context.Context, p Product, hosts []string) (Instance, error) {
	found := make([]Instance, len(hosts))
	errs := make([]error, len(hosts))
	var wg sync.WaitGroup
	for i, host := range hosts {
		wg.Go(func() { found[i], errs[i] = d.find(ctx, p, host) })
	}
	wg.Wait()
	for i, err := range errs {
		if err == nil {
			return found[i], nil
		}
	}
	unverified := false
	for _, err := range errs {
		switch {
		case errors.Is(err, ErrUnverified):
			unverified = true
		case !errors.Is(err, ErrNotRunning):
			return Instance{}, err
		}
	}
	if unverified {
		return Instance{}, ErrUnverified
	}
	return Instance{}, ErrNotRunning
}

// Handler serves GET [SiblingsPath]: {"siblings": [Instance...]} for the
// address the request arrived on. It does no authentication of its own; a
// product registers it behind its session check (any role), so a network peer
// without a session cannot learn what else is installed. The switcher keeps its
// last answer when a lookup fails and says nothing, so logger is where the cause is.
func (d *Directory) Handler(logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		addr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
		if !ok {
			apierr.Write(w, r, logger, errors.New("fleet: the request has no local address"))
			return
		}
		siblings := []Instance{}
		// A zoned IPv6 link-local address is not something the switcher can
		// link to, so it simply lists nothing.
		if host, _, err := net.SplitHostPort(addr.String()); err == nil && checkHost(host) == nil {
			found, err := d.Siblings(r.Context(), host)
			if err != nil {
				apierr.Write(w, r, logger, apierr.Wrap(err, apierr.Unavailable,
					"The other products on this computer could not be looked up.",
					"Try again. If it keeps failing, this product's log has the cause."))
				return
			}
			siblings = found
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(struct {
			Siblings []Instance `json:"siblings"`
		}{siblings})
	})
}

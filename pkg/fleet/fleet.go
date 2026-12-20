// SPDX-License-Identifier: BUSL-1.1

// Package fleet is what one product needs to know to find another on the same
// machine: each product's name, display name and canonical port, and a probe
// that finds the port a product actually bound.
//
// Discovery probes ports rather than reading pkg/instance lock files: those
// live in a 0700 data directory owned by the service account, which neither a
// desktop user nor a sibling service can read. The products' fallback windows
// overlap (seed's 8443..8452 covers every other canonical port), so a probe
// checks which product answered through the product field of /__version.
//
// Product copy beyond the display name stays in the product; the table holds
// only what discovery and the switcher need.
package fleet

import (
	"slices"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

// The fleet names, as each product sets them in buildinfo.Info.Product.
const (
	Seed    = "seed"
	Stem    = "stem"
	NIAC    = "niac"
	Trellis = "trellis"
)

// Product is one row of the fleet table.
type Product struct {
	Name        string
	DisplayName string
	// Port is the canonical port. A product that finds it taken binds the
	// first free one in Port+1..Port+httpserver.MaxPortOffset.
	Port uint16
}

var table = []Product{
	{Name: Seed, DisplayName: "Seed", Port: 8443},
	{Name: Stem, DisplayName: "Stem", Port: 8444},
	{Name: NIAC, DisplayName: "NIAC", Port: 8445},
	{Name: Trellis, DisplayName: "Trellis", Port: 8446},
}

// Products returns the fleet table in canonical-port order.
func Products() []Product {
	return slices.Clone(table)
}

// Lookup returns the table row for name.
func Lookup(name string) (Product, bool) {
	i := slices.IndexFunc(table, func(p Product) bool { return p.Name == name })
	if i < 0 {
		return Product{}, false
	}
	return table[i], true
}

// Ports is every port the product can bind under the default address: the
// canonical port first, then the fallback window httpserver.Bind walks.
func (p Product) Ports() []uint16 {
	ports := make([]uint16, 0, httpserver.MaxPortOffset+1)
	for offset := range uint16(httpserver.MaxPortOffset + 1) {
		ports = append(ports, p.Port+offset)
	}
	return ports
}

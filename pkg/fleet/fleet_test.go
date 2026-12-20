// SPDX-License-Identifier: BUSL-1.1

package fleet_test

import (
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/fleet"
	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

func TestTable(t *testing.T) {
	want := map[string]uint16{fleet.Seed: 8443, fleet.Stem: 8444, fleet.NIAC: 8445, fleet.Trellis: 8446}
	products := fleet.Products()
	if len(products) != len(want) {
		t.Fatalf("table has %d products, want %d", len(products), len(want))
	}
	for _, p := range products {
		if want[p.Name] != p.Port {
			t.Errorf("%s: port %d, want %d", p.Name, p.Port, want[p.Name])
		}
		if p.DisplayName == "" {
			t.Errorf("%s: no display name", p.Name)
		}
		got, ok := fleet.Lookup(p.Name)
		if !ok || got != p {
			t.Errorf("Lookup(%q) = %+v, %v", p.Name, got, ok)
		}
	}
	if _, ok := fleet.Lookup("unknown"); ok {
		t.Error("Lookup found a product outside the table")
	}
}

func TestPortsIsTheBindWindow(t *testing.T) {
	stem, _ := fleet.Lookup(fleet.Stem)
	ports := stem.Ports()
	if len(ports) != httpserver.MaxPortOffset+1 || ports[0] != 8444 || int(ports[len(ports)-1]) != 8444+httpserver.MaxPortOffset {
		t.Fatalf("Ports = %v, want 8444..%d", ports, 8444+httpserver.MaxPortOffset)
	}
}

func TestProductsIsACopy(t *testing.T) {
	fleet.Products()[0].Port = 1
	if p, _ := fleet.Lookup(fleet.Seed); p.Port != 8443 {
		t.Fatal("Products exposed the table to mutation")
	}
}

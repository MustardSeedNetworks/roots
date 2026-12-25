// SPDX-License-Identifier: BUSL-1.1

package hostservice_test

import (
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/hostservice"
)

// On every system, so that a product's tests on Linux show it too.
func TestCheckByHandNeedsTheServicesName(t *testing.T) {
	if err := (hostservice.Service{}).CheckByHand(hostservice.ByHand{}); err == nil {
		t.Error("a Service without a name is accepted")
	}
}

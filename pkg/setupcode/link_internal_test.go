// SPDX-License-Identifier: BUSL-1.1

package setupcode

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

// ReadLink quotes the code Issue wrote, so the link redeems.
func TestReadLinkRedeems(t *testing.T) {
	m, _ := newManager(t, time.Minute)
	issued, err := m.Issue()
	if err != nil {
		t.Fatal(err)
	}
	link, err := ReadLink(issued.Path, "localhost", 8443)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	claimed := false
	if err := m.Redeem(t.Context(), strings.TrimPrefix(u.Fragment, "code="), func(context.Context) error {
		claimed = true
		return nil
	}); err != nil || !claimed {
		t.Fatalf("Redeem with the link's code = %v, claimed %v", err, claimed)
	}
}

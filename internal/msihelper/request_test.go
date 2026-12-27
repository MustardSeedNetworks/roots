// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

func TestARemovalDropsTheUpdateThatWaits(t *testing.T) {
	s, _, _ := setupTest(t)
	if err := dropRequest(s); err != nil || len(mustFind(t, s).Left) != 0 {
		t.Fatalf("without data: %v, left %v", err, mustFind(t, s).Left)
	}
	makeDir(t, s.data)
	if err := update.SaveRequest(s.data, update.Request{Action: update.ActionInstall, Trigger: update.TriggerRequest, By: "admin", RequestedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := dropRequest(s); err != nil || len(mustFind(t, s).Left) != 0 {
			t.Fatalf("dropRequest = %v, left %v", err, mustFind(t, s).Left)
		}
	}
	if _, found, err := update.PendingRequest(s.data); err != nil || found {
		t.Errorf("it still waits: %v, %v", found, err)
	}
	if !isThere(filepath.Join(s.data, "file")) {
		t.Error("the data are gone")
	}
}

func TestARequestThatStaysIsNamed(t *testing.T) {
	s, _, _ := setupTest(t)
	stays := filepath.Join(makeDir(t, s.data), updateRequest)
	makeDir(t, stays) // a folder with something in it cannot be removed like a file
	if err := dropRequest(s); err != nil || !strings.Contains(mustFind(t, s).Left["DiscardSettings"], stays) {
		t.Errorf("dropRequest = %v, left %v", err, mustFind(t, s).Left)
	}
	if err := os.RemoveAll(stays); err != nil {
		t.Fatal(err)
	}
	if err := dropRequest(s); err != nil || len(mustFind(t, s).Left) != 0 {
		t.Errorf("once it is gone: %v, left %v", err, mustFind(t, s).Left)
	}
}

// A link in the place of the request goes itself, and not what it leads to.
func TestDroppingARequestFollowsNoLink(t *testing.T) {
	s, _, _ := setupTest(t)
	makeDir(t, s.data)
	elsewhere := makeDir(t, filepath.Dir(s.data), "elsewhere")
	link(t, elsewhere, filepath.Join(s.data, updateRequest))
	if err := dropRequest(s); err != nil || isThere(filepath.Join(s.data, updateRequest)) || !isThere(filepath.Join(elsewhere, "file")) {
		t.Errorf("dropRequest = %v, left %v", err, mustFind(t, s).Left)
	}
}

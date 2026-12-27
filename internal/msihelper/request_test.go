// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestARemovalDropsTheUpdateThatWaits(t *testing.T) {
	s, _, _ := setupTest(t)
	if err := dropRequest(s); err != nil || len(mustFind(t, s).Left) != 0 {
		t.Fatalf("without data: %v, left %v", err, mustFind(t, s).Left)
	}
	waits := filepath.Join(makeDir(t, s.data), updateRequest)
	if err := os.WriteFile(waits, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := dropRequest(s); err != nil || len(mustFind(t, s).Left) != 0 {
			t.Fatalf("dropRequest = %v, left %v", err, mustFind(t, s).Left)
		}
	}
	if isThere(waits) {
		t.Error("it still waits")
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

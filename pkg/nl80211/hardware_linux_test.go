// SPDX-License-Identifier: BUSL-1.1

//go:build linux

package nl80211

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/mdlayher/netlink"

	"github.com/MustardSeedNetworks/roots/pkg/dot11"
)

// TestHardwareScan scans with a real radio. It runs only when
// NL80211_TEST_INTERFACE names a station interface, for example
//
//	NL80211_TEST_INTERFACE=wlan0 go test -run TestHardwareScan -v ./pkg/nl80211
//
// As root it triggers a fresh scan; without CAP_NET_ADMIN it checks that the
// trigger is refused as a permission error and reads the kernel's last
// results instead, as an unprivileged caller would.
func TestHardwareScan(t *testing.T) {
	name := os.Getenv("NL80211_TEST_INTERFACE")
	if name == "" {
		t.Skip("NL80211_TEST_INTERFACE not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	c, err := Dial()
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer func() { _ = c.Close() }()

	ifi := findInterface(ctx, t, c, name)

	start := time.Now()
	switch freqs, err := c.TriggerScan(ctx, ifi.Index); {
	case err == nil || errors.Is(err, ErrOtherScan):
		t.Logf("scan finished in %s (%v) on %v", time.Since(start).Round(time.Millisecond), err, freqs)
		if len(freqs) == 0 {
			t.Error("the kernel names no channel the scan covered")
		}
	case errors.Is(err, os.ErrPermission):
		t.Logf("trigger refused without CAP_NET_ADMIN (%v); reading the last results", err)
		if os.Getenv("NL80211_TEST_AWAIT") != "" {
			awaitOtherScan(ctx, t, c, ifi.Index)
		}
	default:
		t.Fatalf("TriggerScan: %v", err)
	}

	table, err := c.ScanResults(ctx, ifi.Index)
	if err != nil {
		t.Fatalf("ScanResults: %v", err)
	}
	if len(table) == 0 {
		t.Fatal("ScanResults returned no BSS")
	}
	associated := 0
	for _, b := range table {
		if b.HasSignalMBm && b.SignalMBm >= 0 {
			t.Errorf("%s: signal %d mBm is not negative", b.BSSID, b.SignalMBm)
		}
		if b.FreqMHz < 2400 || b.FreqMHz > 7200 {
			t.Errorf("%s: frequency %d MHz outside 2.4-7.1 GHz", b.BSSID, b.FreqMHz)
		}
		if b.Associated {
			associated++
		}
		bss := dot11.ParseBSS(b.IEs, b.Capability, b.FreqMHz)
		t.Logf("%s %5d MHz %6.2f dBm ch %3d assoc=%-5v %q",
			b.BSSID, b.FreqMHz, float64(b.SignalMBm)/100, bss.Channel, b.Associated, bss.SSID)
	}
	if associated > 1 {
		t.Errorf("%d BSS marked associated, want at most 1", associated)
	}
	t.Logf("%d BSS on %s (index %d, wiphy %d), %d associated", len(table), ifi.Name, ifi.Index, ifi.Wiphy, associated)
}

// awaitOtherScan waits, unprivileged, for a scan something else triggers on
// the interface (NL80211_TEST_AWAIT set; run `nmcli device wifi rescan`
// meanwhile), which exercises the subscription and notification filter a
// root run would.
func awaitOtherScan(ctx context.Context, t *testing.T, c *Client, ifindex uint32) {
	t.Helper()
	listener, err := c.subscribe()
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer func() { _ = listener.Close() }()
	start := time.Now()
	freqs, err := waitForScan(ctx, listener, ifindex)
	if err != nil {
		t.Fatalf("waitForScan: %v", err)
	}
	t.Logf("another process's scan finished after %s on %v", time.Since(start).Round(time.Millisecond), freqs)
}

func findInterface(ctx context.Context, t *testing.T, c *Client, name string) Interface {
	t.Helper()
	list, err := c.Interfaces(ctx)
	if err != nil {
		t.Fatalf("Interfaces: %v", err)
	}
	for _, ifi := range list {
		t.Logf("interface %+v station=%v", ifi, ifi.Station())
		if ifi.Name == name {
			if !ifi.Station() {
				t.Fatalf("%s is not a station interface", name)
			}
			return ifi
		}
	}
	t.Fatalf("no wireless interface %s", name)
	return Interface{}
}

// TestHardwareMonitor pauses the radio's P2P device and adds a monitor
// interface beside NL80211_TEST_MONITOR, then undoes both. The caller takes
// that interface's link down first; it needs root.
func TestHardwareMonitor(t *testing.T) {
	name := os.Getenv("NL80211_TEST_MONITOR")
	if name == "" {
		t.Skip("NL80211_TEST_MONITOR not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := Dial()
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer func() { _ = c.Close() }()

	managed := findInterface(ctx, t, c, name)
	before, err := c.P2PDevices(ctx)
	if err != nil {
		t.Fatalf("P2PDevices: %v", err)
	}
	t.Logf("P2P devices: %+v", before)
	for _, dev := range before {
		if err := c.StopP2PDevice(ctx, dev); err != nil {
			t.Errorf("StopP2PDevice: %v", err)
		}
		defer func() {
			if err := c.StartP2PDevice(ctx, dev); err != nil {
				t.Errorf("StartP2PDevice: %v", err)
			}
		}()
	}

	added, err := c.AddMonitor(ctx, managed.Wiphy, "rootsmon0")
	if err != nil {
		t.Fatalf("AddMonitor: %v", err)
	}
	deleted := false
	defer func() {
		if !deleted {
			_ = c.DeleteMonitor(ctx, added)
		}
	}()
	listed, err := c.Interfaces(ctx)
	if err != nil || !slices.Contains(listed, added) || added.Type != IfTypeMonitor {
		t.Errorf("AddMonitor said %+v, listed %+v, %v", added, listed, err)
	}
	if _, err := c.AddMonitor(ctx, managed.Wiphy, "rootsmon0"); !errors.Is(err, os.ErrExist) {
		t.Errorf("AddMonitor with a name in use = %v", err)
	}
	if err := c.DeleteMonitor(ctx, managed); !errors.Is(err, ErrNoSuchDevice) {
		t.Fatalf("DeleteMonitor of the managed interface = %v", err)
	}
	// The raw command, past the check on the name: what the kernel says when
	// the name is taken after all must count as its refusal.
	attrs := encode(t, func(ae *netlink.AttributeEncoder) {
		ae.Uint32(attrWiphy, managed.Wiphy)
		ae.String(attrIfname, "rootsmon0")
		ae.Uint32(attrIftype, uint32(IfTypeMonitor))
	})
	if _, err := c.execute(ctx, cmdNewInterface, attrs, 0); !refused(err) {
		t.Errorf("a taken name = %v, want a refusal", err)
	}
	// An answer nobody read, as after a deadline: the interface is there, and
	// the removal finds it.
	attrs = encode(t, func(ae *netlink.AttributeEncoder) {
		ae.Uint32(attrWiphy, managed.Wiphy)
		ae.String(attrIfname, "rootsmon1")
		ae.Uint32(attrIftype, uint32(IfTypeMonitor))
	})
	if _, err := c.execute(ctx, cmdNewInterface, attrs, 0); err != nil {
		t.Fatalf("add rootsmon1: %v", err)
	}
	if err := c.removeHalfMade(ctx, managed.Wiphy, "rootsmon1"); err != nil {
		t.Errorf("removeHalfMade: %v", err)
	}
	if listed, err := c.Interfaces(ctx); err != nil || !slices.Contains(listed, added) || len(listed) != 2 {
		t.Errorf("after removing rootsmon1: %+v, %v", listed, err)
	}
	tuneEverywhere(ctx, t, c, added)
	after, err := c.P2PDevices(ctx)
	if err != nil || !slices.Equal(after, before) {
		t.Errorf("paused P2P devices = %+v, %v, want %+v", after, err, before)
	}
	if err := c.DeleteMonitor(ctx, added); err != nil {
		t.Fatalf("DeleteMonitor: %v", err)
	}
	deleted = true
	left, err := c.Interfaces(ctx)
	if err != nil || slices.Contains(left, added) {
		t.Errorf("after deleting: %+v, %v", left, err)
	}
}

// tuneEverywhere puts the monitor interface on every channel the radio lists.
func tuneEverywhere(ctx context.Context, t *testing.T, c *Client, monitor Interface) {
	t.Helper()
	if out, err := exec.CommandContext(ctx, "ip", "link", "set", monitor.Name, "up").CombinedOutput(); err != nil {
		t.Fatalf("raise %s: %v, %s", monitor.Name, err, out)
	}
	freqs, err := c.Frequencies(ctx, monitor.Wiphy)
	if err != nil || !slices.Contains(freqs, 2412) {
		t.Fatalf("Frequencies = %v, %v", freqs, err)
	}
	start := time.Now()
	for _, mhz := range freqs {
		if err := c.TuneMonitor(ctx, monitor, mhz); err != nil {
			t.Errorf("TuneMonitor: %v", err)
		}
	}
	t.Logf("%d channels in %s: %v", len(freqs), time.Since(start).Round(time.Millisecond), freqs)
}

// SPDX-License-Identifier: BUSL-1.1

// Package nl80211 scans for Wi-Fi networks through the Linux kernel's nl80211
// interface over generic netlink: it lists the wireless interfaces, triggers
// an active scan and waits for it to finish, and dumps the kernel's BSS table.
// It also adds, tunes and deletes the monitor interface a capture listens on,
// and pauses the P2P device that would keep that interface off its channels.
//
// It reports what the kernel says, not what it means. A [BSS] carries the
// raw signal in mBm, the capability field and the information elements
// undecoded; [github.com/MustardSeedNetworks/roots/pkg/dot11.ParseBSS]
// reads the elements, and converting the signal, choosing between the probe
// response and beacon elements, and classifying security stay with the
// caller.
//
// Only Linux has nl80211. Elsewhere [Dial] returns [ErrUnsupported].
package nl80211

import (
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/mdlayher/genetlink"
	"github.com/mdlayher/netlink"
)

var (
	// ErrUnsupported means this platform has no nl80211.
	ErrUnsupported = errors.New("nl80211: only supported on Linux")

	// ErrNotAvailable means the kernel has no nl80211 family: it was built
	// without cfg80211, or the process runs in a container without the
	// wireless stack.
	ErrNotAvailable = errors.New("nl80211: kernel has no nl80211 family")

	// ErrScanAborted means the kernel abandoned the scan, usually because the
	// radio was needed for something else. Whatever it saw before stopping is
	// still in the BSS table, so [Client.ScanResults] may still be worth
	// reading.
	ErrScanAborted = errors.New("nl80211: scan aborted")

	// ErrOtherScan means another program was scanning, so [Client.TriggerScan] waited
	// for that scan instead of starting its own. It may have covered few channels, and
	// may have asked for one network only.
	ErrOtherScan = errors.New("nl80211: another program was scanning")

	// ErrNoSuchDevice means the radio does not have the monitor interface or
	// P2P device a change names, exactly as the caller described it. Nothing
	// was changed.
	ErrNoSuchDevice = errors.New("nl80211: the radio has no such device")
)

// Values from the kernel's include/uapi/linux/nl80211.h. They are spelled out
// here because golang.org/x/sys/unix defines them for Linux only, and the
// decoding below is pure and runs everywhere.
const (
	familyName = "nl80211"
	groupScan  = "scan"

	cmdGetWiphy       = 1
	cmdGetInterface   = 5
	cmdNewInterface   = 7
	cmdDelInterface   = 8
	cmdGetScan        = 32
	cmdTriggerScan    = 33
	cmdNewScanResults = 34
	cmdScanAborted    = 35
	cmdSetChannel     = 65
	cmdStartP2PDevice = 89
	cmdStopP2PDevice  = 90

	attrWiphy          = 1
	attrIfindex        = 3
	attrIfname         = 4
	attrIftype         = 5
	attrWiphyBands     = 22
	attrWiphyFreq      = 38
	attrScanFreqs      = 44
	attrScanSSIDs      = 45
	attrBSS            = 47
	attrWdev           = 153
	attrSplitWiphyDump = 174

	bandFreqs    = 1
	freqMHz      = 1
	freqDisabled = 2

	bssBSSID               = 1
	bssFrequency           = 2
	bssCapability          = 5
	bssInformationElements = 6
	bssSignalMBM           = 7
	bssSignalUnspec        = 8
	bssStatus              = 9
	bssSeenMsAgo           = 10
	bssBeaconIEs           = 11

	bssStatusAssociated = 1
)

// macLen is the length of an IEEE 802 MAC address. A BSS reporting any other
// BSSID length is malformed and dropped.
const macLen = 6

// IfType is an interface's mode (enum nl80211_iftype).
type IfType uint32

// Interface modes a caller needs to tell apart. The kernel reports others
// (AP, mesh point, P2P client) as their numeric value.
const (
	// IfTypeUnspecified is also what an interface reports when its driver
	// omits the type attribute.
	IfTypeUnspecified IfType = 0
	IfTypeStation     IfType = 2
	IfTypeMonitor     IfType = 6
	IfTypeP2PDevice   IfType = 10
)

// Interface is one wireless network interface the kernel reports.
type Interface struct {
	// Index is the network interface index scans are requested on.
	Index uint32
	Name  string
	// Wiphy is the index of the radio the interface lives on. A monitor
	// interface for the same radio must be created on the same wiphy.
	Wiphy uint32
	Type  IfType
}

// Station reports whether the interface can scan for networks: a station,
// or one whose driver omits its type. Treating the omission as a station
// keeps a host whose driver leaves the attribute out from looking as if it
// had no Wi-Fi at all.
func (i Interface) Station() bool {
	return i.Type == IfTypeStation || i.Type == IfTypeUnspecified
}

// BSS is one entry of the kernel's scan table, as reported.
type BSS struct {
	BSSID   net.HardwareAddr
	FreqMHz int

	// SignalMBm is the received signal in mBm (100 * dBm), valid when
	// HasSignalMBm. Most drivers report this.
	SignalMBm    int32
	HasSignalMBm bool
	// SignalUnspec is a driver-defined 0..100 figure, valid when
	// HasSignalUnspec. A few full-MAC drivers report only this.
	SignalUnspec    uint8
	HasSignalUnspec bool

	// Capability is the 802.11 Capability Information field.
	Capability uint16
	// IEs are the information elements of the most recent frame the kernel
	// kept for this BSS, a probe response or a beacon. BeaconIEs are the
	// last beacon's, when the kernel kept it separately.
	IEs       []byte
	BeaconIEs []byte

	// SeenAgo is how long before the read the radio last heard this BSS, valid
	// when HasSeenAgo. The kernel keeps entries for a while after the scan that
	// found them, so an entry alone does not say the BSS is there now. Without
	// HasSeenAgo the age is unknown, not zero.
	SeenAgo    time.Duration
	HasSeenAgo bool

	// Associated is true for the BSS this interface is joined to.
	Associated bool
}

// parseInterface decodes one NL80211_CMD_GET_INTERFACE reply. ok is false
// for a message with no interface index, which names no usable interface.
func parseInterface(data []byte) (Interface, bool, error) {
	ad, err := netlink.NewAttributeDecoder(data)
	if err != nil {
		return Interface{}, false, err
	}
	var ifi Interface
	for ad.Next() {
		switch ad.Type() {
		case attrIfindex:
			ifi.Index = ad.Uint32()
		case attrIfname:
			ifi.Name = ad.String()
		case attrIftype:
			ifi.Type = IfType(ad.Uint32())
		case attrWiphy:
			ifi.Wiphy = ad.Uint32()
		}
	}
	if err := ad.Err(); err != nil {
		return Interface{}, false, err
	}
	return ifi, ifi.Index != 0, nil
}

// parseScan decodes an NL80211_CMD_GET_SCAN dump. A message may carry no BSS
// attribute; an entry without a 6-byte BSSID is dropped.
func parseScan(msgs []genetlink.Message) ([]BSS, error) {
	found := make([]BSS, 0, len(msgs))
	for _, m := range msgs {
		ad, err := netlink.NewAttributeDecoder(m.Data)
		if err != nil {
			return nil, err
		}
		for ad.Next() {
			if ad.Type() != attrBSS {
				continue
			}
			var bss BSS
			ad.Nested(bss.decode)
			if len(bss.BSSID) == macLen {
				found = append(found, bss)
			}
		}
		if err := ad.Err(); err != nil {
			return nil, err
		}
	}
	return found, nil
}

// decode fills b from the attributes nested in NL80211_ATTR_BSS. The decoder
// records a wrongly sized attribute as an error, which Nested hands back to
// the outer decoder.
func (b *BSS) decode(ad *netlink.AttributeDecoder) error {
	for ad.Next() {
		switch ad.Type() {
		case bssBSSID:
			b.BSSID = net.HardwareAddr(ad.Bytes())
		case bssFrequency:
			b.FreqMHz = int(ad.Uint32())
		case bssSignalMBM:
			// Signed: reading it as a uint32 would turn every real, negative
			// reading into a huge positive one.
			b.SignalMBm, b.HasSignalMBm = ad.Int32(), true
		case bssSignalUnspec:
			b.SignalUnspec, b.HasSignalUnspec = ad.Uint8(), true
		case bssCapability:
			b.Capability = ad.Uint16()
		case bssInformationElements:
			b.IEs = ad.Bytes()
		case bssBeaconIEs:
			b.BeaconIEs = ad.Bytes()
		case bssStatus:
			b.Associated = ad.Uint32() == bssStatusAssociated
		case bssSeenMsAgo:
			b.SeenAgo, b.HasSeenAgo = time.Duration(ad.Uint32())*time.Millisecond, true
		}
	}
	return nil
}

// scanDone reports whether a message on the scan multicast group ends the
// scan on interface ifindex, on which channels, and with what result.
// Notifications for other interfaces, and the group's other commands, do not.
func scanDone(m genetlink.Message, ifindex uint32) ([]uint32, bool, error) {
	if m.Header.Command != cmdNewScanResults && m.Header.Command != cmdScanAborted {
		return nil, false, nil
	}
	ad, err := netlink.NewAttributeDecoder(m.Data)
	if err != nil {
		return nil, false, fmt.Errorf("nl80211: decode scan notification: %w", err)
	}
	var index uint32
	var freqs []uint32
	for ad.Next() {
		switch ad.Type() {
		case attrIfindex:
			index = ad.Uint32()
		case attrScanFreqs:
			ad.Nested(func(list *netlink.AttributeDecoder) error {
				for list.Next() {
					freqs = append(freqs, list.Uint32())
				}
				return nil
			})
		}
	}
	if err := ad.Err(); err != nil {
		return nil, false, fmt.Errorf("nl80211: decode scan notification: %w", err)
	}
	if index != ifindex {
		return nil, false, nil
	}
	if m.Header.Command == cmdScanAborted {
		return nil, true, ErrScanAborted
	}
	return freqs, true, nil
}

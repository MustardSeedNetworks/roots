// SPDX-License-Identifier: BUSL-1.1

package nl80211

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mdlayher/genetlink"
	"github.com/mdlayher/netlink"
)

var testBSSID = []byte{0x02, 0x11, 0x22, 0x33, 0x44, 0x55}

// encode builds attribute bytes, failing the test on an encoding error.
func encode(t testing.TB, fill func(ae *netlink.AttributeEncoder)) []byte {
	t.Helper()
	ae := netlink.NewAttributeEncoder()
	fill(ae)
	b, err := ae.Encode()
	if err != nil {
		t.Fatalf("encode attributes: %v", err)
	}
	return b
}

// bssMessage wraps one set of NL80211_BSS_* attributes in NL80211_ATTR_BSS.
func bssMessage(t testing.TB, fill func(ae *netlink.AttributeEncoder)) genetlink.Message {
	t.Helper()
	return genetlink.Message{Data: encode(t, func(ae *netlink.AttributeEncoder) {
		ae.Uint32(attrIfindex, 3)
		ae.Nested(attrBSS, func(nae *netlink.AttributeEncoder) error {
			fill(nae)
			return nil
		})
	})}
}

func TestParseScan(t *testing.T) {
	full := bssMessage(t, func(ae *netlink.AttributeEncoder) {
		ae.Bytes(bssBSSID, testBSSID)
		ae.Uint32(bssFrequency, 5500)
		ae.Int32(bssSignalMBM, -6400)
		ae.Uint16(bssCapability, 0x0411)
		ae.Bytes(bssInformationElements, []byte{0, 3, 'l', 'a', 'b'})
		ae.Bytes(bssBeaconIEs, []byte{0, 0})
		ae.Uint32(bssStatus, bssStatusAssociated)
		ae.Uint32(bssSeenMsAgo, 1500)
		ae.Uint64(3, 12345) // NL80211_BSS_TSF: not reported, skipped
	})
	unspec := bssMessage(t, func(ae *netlink.AttributeEncoder) {
		ae.Bytes(bssBSSID, testBSSID)
		ae.Uint8(bssSignalUnspec, 73)
		ae.Uint32(bssStatus, 0) // authenticated, not associated
	})
	justNow := bssMessage(t, func(ae *netlink.AttributeEncoder) {
		ae.Bytes(bssBSSID, testBSSID)
		ae.Uint32(bssSeenMsAgo, 0)
	})
	bare := bssMessage(t, func(ae *netlink.AttributeEncoder) { ae.Bytes(bssBSSID, testBSSID) })
	shortBSSID := bssMessage(t, func(ae *netlink.AttributeEncoder) {
		ae.Bytes(bssBSSID, testBSSID[:4])
	})
	noBSS := genetlink.Message{Data: encode(t, func(ae *netlink.AttributeEncoder) {
		ae.Uint32(attrIfindex, 3)
	})}
	twoInOne := genetlink.Message{Data: encode(t, func(ae *netlink.AttributeEncoder) {
		for range 2 {
			ae.Nested(attrBSS, func(nae *netlink.AttributeEncoder) error {
				nae.Bytes(bssBSSID, testBSSID)
				return nil
			})
		}
	})}
	badFreq := bssMessage(t, func(ae *netlink.AttributeEncoder) {
		ae.Bytes(bssBSSID, testBSSID)
		ae.Uint16(bssFrequency, 2412) // u32 on the wire
	})

	tests := []struct {
		name    string
		msgs    []genetlink.Message
		want    []BSS
		wantErr bool
	}{
		{name: "empty dump", want: []BSS{}},
		{
			name: "every attribute",
			msgs: []genetlink.Message{full},
			want: []BSS{{
				BSSID:        testBSSID,
				FreqMHz:      5500,
				SignalMBm:    -6400,
				HasSignalMBm: true,
				Capability:   0x0411,
				IEs:          []byte{0, 3, 'l', 'a', 'b'},
				BeaconIEs:    []byte{0, 0},
				Associated:   true,
				SeenAgo:      1500 * time.Millisecond,
				HasSeenAgo:   true,
			}},
		},
		{
			name: "unspecified signal only",
			msgs: []genetlink.Message{unspec},
			want: []BSS{{BSSID: testBSSID, SignalUnspec: 73, HasSignalUnspec: true}},
		},
		{
			name: "heard just now, and age unknown",
			msgs: []genetlink.Message{justNow, bare},
			want: []BSS{{BSSID: testBSSID, HasSeenAgo: true}, {BSSID: testBSSID}},
		},
		{name: "short BSSID dropped", msgs: []genetlink.Message{shortBSSID}, want: []BSS{}},
		{name: "message without BSS", msgs: []genetlink.Message{noBSS}, want: []BSS{}},
		{
			name: "two BSS in one message",
			msgs: []genetlink.Message{twoInOne},
			want: []BSS{{BSSID: testBSSID}, {BSSID: testBSSID}},
		},
		{name: "wrongly sized attribute", msgs: []genetlink.Message{full, badFreq}, wantErr: true},
		{name: "truncated attribute", msgs: []genetlink.Message{{Data: []byte{8, 0, 3}}}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseScan(tt.msgs)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseScan error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if len(got) != len(tt.want) {
				t.Fatalf("parseScan returned %d BSS, want %d: %+v", len(got), len(tt.want), got)
			}
			for i := range got {
				assertBSS(t, got[i], tt.want[i])
			}
		})
	}
}

func assertBSS(t *testing.T, got, want BSS) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("BSS = %+v, want %+v", got, want)
	}
}

func TestParseInterface(t *testing.T) {
	tests := []struct {
		name    string
		data    []byte
		want    Interface
		wantOK  bool
		wantErr bool
	}{
		{
			name: "station",
			data: encode(t, func(ae *netlink.AttributeEncoder) {
				ae.Uint32(attrWiphy, 1)
				ae.Uint32(attrIfindex, 4)
				ae.String(attrIfname, "wlp2s0")
				ae.Uint32(attrIftype, uint32(IfTypeStation))
				ae.Uint64(0x99, 7) // an attribute this package does not read
			}),
			want:   Interface{Index: 4, Name: "wlp2s0", Wiphy: 1, Type: IfTypeStation},
			wantOK: true,
		},
		{
			name: "no index",
			data: encode(t, func(ae *netlink.AttributeEncoder) {
				ae.String(attrIfname, "wlan0")
			}),
			want: Interface{Name: "wlan0"},
		},
		{
			name: "wrongly sized index",
			data: encode(t, func(ae *netlink.AttributeEncoder) {
				ae.Uint8(attrIfindex, 4)
			}),
			wantErr: true,
		},
		{name: "truncated", data: []byte{4}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok, err := parseInterface(tt.data)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseInterface error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("parseInterface = %+v, %v; want %+v, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestInterfaceStation(t *testing.T) {
	for _, tt := range []struct {
		typ  IfType
		want bool
	}{
		{IfTypeUnspecified, true},
		{IfTypeStation, true},
		{3, false}, // AP
		{6, false}, // monitor
	} {
		if got := (Interface{Type: tt.typ}).Station(); got != tt.want {
			t.Errorf("Interface{Type: %d}.Station() = %v, want %v", tt.typ, got, tt.want)
		}
	}
}

func notification(t testing.TB, cmd uint8, ifindex uint32, freqs ...uint32) genetlink.Message {
	t.Helper()
	return genetlink.Message{
		Header: genetlink.Header{Command: cmd},
		Data: encode(t, func(ae *netlink.AttributeEncoder) {
			ae.Uint32(attrWiphy, 0)
			ae.Uint32(attrIfindex, ifindex)
			ae.Nested(attrScanFreqs, func(list *netlink.AttributeEncoder) error {
				for i, mhz := range freqs {
					list.Uint32(uint16(i), mhz)
				}
				return nil
			})
		}),
	}
}

func TestScanDone(t *testing.T) {
	tests := []struct {
		name     string
		msg      genetlink.Message
		wantDone bool
		want     []uint32
		wantErr  error
	}{
		{name: "results for this interface", msg: notification(t, cmdNewScanResults, 4), wantDone: true},
		{name: "aborted on this interface", msg: notification(t, cmdScanAborted, 4), wantDone: true, wantErr: ErrScanAborted},
		{name: "results for another interface", msg: notification(t, cmdNewScanResults, 5)},
		{name: "trigger echo", msg: notification(t, cmdTriggerScan, 4)},
		{name: "channels", msg: notification(t, cmdNewScanResults, 4, 2412, 6975), wantDone: true, want: []uint32{2412, 6975}},
		{
			name: "wrongly sized channel",
			msg: genetlink.Message{
				Header: genetlink.Header{Command: cmdNewScanResults},
				Data: encode(t, func(ae *netlink.AttributeEncoder) {
					ae.Uint32(attrIfindex, 4)
					ae.Nested(attrScanFreqs, func(list *netlink.AttributeEncoder) error {
						list.Uint16(0, 2412)
						return nil
					})
				}),
			},
			wantErr: errAny,
		},
		{
			name:    "truncated",
			msg:     genetlink.Message{Header: genetlink.Header{Command: cmdNewScanResults}, Data: []byte{9}},
			wantErr: errAny,
		},
		{
			name: "wrongly sized index",
			msg: genetlink.Message{
				Header: genetlink.Header{Command: cmdNewScanResults},
				Data:   encode(t, func(ae *netlink.AttributeEncoder) { ae.Uint16(attrIfindex, 4) }),
			},
			wantErr: errAny,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			freqs, done, err := scanDone(tt.msg, 4)
			if !slices.Equal(freqs, tt.want) {
				t.Errorf("channels = %v, want %v", freqs, tt.want)
			}
			if done != tt.wantDone {
				t.Errorf("done = %v, want %v", done, tt.wantDone)
			}
			assertErr(t, err, tt.wantErr)
		})
	}
}

// errAny marks a case that expects some error without naming it.
var errAny = errors.New("any error")

func assertErr(t *testing.T, err, want error) {
	t.Helper()
	switch {
	case want == nil:
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	case errors.Is(want, errAny):
		if err == nil {
			t.Fatal("expected an error")
		}
	case !errors.Is(err, want):
		t.Fatalf("error = %v, want %v", err, want)
	}
}

// The fuzz targets feed hostile attribute bytes to each decoder. A decoder
// may reject its input but must not panic, must keep its own invariants, and
// must not alias the caller's buffer.

func FuzzParseScan(f *testing.F) {
	f.Add(bssMessage(f, func(ae *netlink.AttributeEncoder) {
		ae.Bytes(bssBSSID, testBSSID)
		ae.Uint32(bssFrequency, 2412)
		ae.Int32(bssSignalMBM, -5000)
		ae.Bytes(bssInformationElements, []byte{0, 1, 'x'})
	}).Data)
	f.Add([]byte{})
	f.Add([]byte{4, 0, 47, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		in := bytes.Clone(data)
		got, err := parseScan([]genetlink.Message{{Data: in}})
		if err != nil {
			return
		}
		for i := range in {
			in[i] ^= 0xff
		}
		again, err := parseScan([]genetlink.Message{{Data: data}})
		if err != nil || len(again) != len(got) {
			t.Fatalf("second parse = %d BSS, %v; want %d", len(again), err, len(got))
		}
		for i, b := range got {
			if len(b.BSSID) != macLen {
				t.Fatalf("BSSID %v has length %d", b.BSSID, len(b.BSSID))
			}
			if !bytes.Equal(b.BSSID, again[i].BSSID) || !bytes.Equal(b.IEs, again[i].IEs) ||
				!bytes.Equal(b.BeaconIEs, again[i].BeaconIEs) {
				t.Fatal("decoded BSS aliases the input buffer")
			}
		}
	})
}

func FuzzParseInterface(f *testing.F) {
	f.Add(encode(f, func(ae *netlink.AttributeEncoder) {
		ae.Uint32(attrIfindex, 4)
		ae.String(attrIfname, "wlan0")
		ae.Uint32(attrIftype, uint32(IfTypeStation))
	}))
	f.Add(p2pReply(f, 0))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		ifi, ok, err := parseInterface(data)
		if err != nil && (ok || ifi != Interface{}) {
			t.Fatalf("error %v returned with interface %+v, ok %v", err, ifi, ok)
		}
		if ok != (ifi.Index != 0) {
			t.Fatalf("ok = %v for index %d", ok, ifi.Index)
		}
		dev, ok, err := parseP2PDevice(data)
		if (err != nil || !ok) && (ok || dev != P2PDevice{}) {
			t.Fatalf("P2P device %+v returned with ok %v, error %v", dev, ok, err)
		}
	})
}

func FuzzScanDone(f *testing.F) {
	f.Add(uint8(cmdNewScanResults), notification(f, cmdNewScanResults, 4, 2412).Data)
	f.Add(uint8(cmdScanAborted), []byte{8, 0, 3, 0, 4, 0, 0, 0})
	f.Fuzz(func(t *testing.T, cmd uint8, data []byte) {
		_, done, err := scanDone(genetlink.Message{Header: genetlink.Header{Command: cmd}, Data: data}, 4)
		if done && err != nil && !errors.Is(err, ErrScanAborted) {
			t.Fatalf("done with a decode error: %v", err)
		}
		if cmd != cmdNewScanResults && cmd != cmdScanAborted && (done || err != nil) {
			t.Fatalf("command %d ended the scan: %v, %v", cmd, done, err)
		}
	})
}

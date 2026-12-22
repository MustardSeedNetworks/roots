// SPDX-License-Identifier: BUSL-1.1

package dot11

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"reflect"
	"slices"
	"testing"
)

// realBeaconFrame is one beacon captured off an Edimax EW-7611ULB (rtl8xxxu)
// in monitor mode on 2437 MHz, 2026-09-09: a 26-octet radiotap header (TSFT,
// flags, rate, channel, dBm antenna signal, antenna, RX flags) and a WPA2/WPA3
// transition beacon for "ExampleBeacon01" on channel 6. The expected values
// were read off the same frame with tcpdump. Its network name, address and
// device ID are made up, each at its own length.
const realBeaconFrame = "00001a002f4800007c678e510000000000028509a000f200000080000000ffffffffff" +
	"ff245a4c0000c8245a4c0000c8001398810f656a00000064003114000f4578616d706c" +
	"65426561636f6e3031010882848b961224486c0301060504000100000706555320010b" +
	"2420010023021a0046057200010000330c0c0102030405060708090a0b2a010032040c" +
	"18306030180100000fac040100000fac040200000fac02000fac0880000b0500002f12" +
	"7a2d1aad0117ffffffff000000000000000000000000000018048719003d1606000000" +
	"0000000000000000000000000000000000007f080000088000000000dd180050f20201" +
	"01000003a4000027a4000042435e0062322f00dd07000c4300000000dd21000ce70000" +
	"0000bf0cb101c0332aff92042aff9204c0050000002affc303010202dd3900156d0001" +
	"0100010220a68106245a4c0000c7892430303030303030302d303030302d343030302d" +
	"383030302d303030303030303030303030"

const realBeaconRadiotapLen = 26

func mustHex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	return b
}

// radiotapEmpty is a radiotap header with no fields present.
func radiotapEmpty() []byte { return []byte{0, 0, 8, 0, 0, 0, 0, 0} }

// radiotapFlags is a radiotap header carrying only the flags field.
func radiotapFlags(flags byte) []byte { return []byte{0, 0, 9, 0, 0x02, 0, 0, 0, flags} }

var (
	staMAC   = net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}
	apMAC    = net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x02}
	bcastMAC = net.HardwareAddr{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
)

// header builds a three-address 802.11 header.
func header(fc0, fc1 byte, a1, a2, a3 net.HardwareAddr) []byte {
	b := []byte{fc0, fc1, 0, 0}
	b = append(b, a1...)
	b = append(b, a2...)
	b = append(b, a3...)
	return append(b, 0, 0)
}

// beaconBody is the fixed parameters with the given capability, then ies.
func beaconBody(capability uint16, ies ...[]byte) []byte {
	b := make([]byte, 10, 12)
	b = binary.LittleEndian.AppendUint16(b, capability)
	for _, e := range ies {
		b = append(b, e...)
	}
	return b
}

func join(parts ...[]byte) []byte { return slices.Concat(parts...) }

func TestDecodeRealBeacon(t *testing.T) {
	t.Parallel()
	f, err := Decode(mustHex(t, realBeaconFrame))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if f.Kind != KindBeacon || f.BSS == nil {
		t.Fatalf("kind = %v, BSS = %v; want a beacon with a BSS", f.Kind, f.BSS)
	}
	if got := f.BSSID.String(); got != "24:5a:4c:00:00:c8" {
		t.Errorf("BSSID = %s", got)
	}
	if got := f.Receiver.String(); got != "ff:ff:ff:ff:ff:ff" {
		t.Errorf("Receiver = %s", got)
	}
	r := f.Radio
	if !r.HasSignal || r.SignalDBm != -14 || r.HasNoise || r.FreqMHz != 2437 ||
		r.Band != Band24GHz || r.Channel != 6 || r.BadFCS {
		t.Errorf("Radio = %+v, want -14 dBm, no noise, 2437 MHz channel 6", r)
	}
	b := f.BSS
	if b.SSID != "ExampleBeacon01" || b.Channel != 6 || b.CountryCode != "US" {
		t.Errorf("SSID/channel/country = %q/%d/%q", b.SSID, b.Channel, b.CountryCode)
	}
	p := b.Protection
	if !p.Privacy || !p.RSN || !slices.Equal(p.AKMs, []AKM{AKMPSK, AKMSAE}) || !p.PMFCapable || p.PMFRequired {
		t.Errorf("Protection = %+v, want RSN PSK+SAE, PMF capable", p)
	}
	if b.Standard != Standard80211n || !b.HasBSSLoad {
		t.Errorf("standard = %v, BSS load = %v; want 802.11n with BSS Load", b.Standard, b.HasBSSLoad)
	}
}

func TestDecodeKeepsNoReferenceToInput(t *testing.T) {
	t.Parallel()
	raw := mustHex(t, realBeaconFrame)
	f, err := Decode(raw)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	clear(raw)
	if f.BSSID.String() != "24:5a:4c:00:00:c8" || f.BSS.SSID != "ExampleBeacon01" {
		t.Errorf("frame changed when the input buffer was reused: %s %q", f.BSSID, f.BSS.SSID)
	}
}

func TestDecodeStripsFCS(t *testing.T) {
	t.Parallel()
	raw := mustHex(t, realBeaconFrame)
	mac := raw[realBeaconRadiotapLen:]

	plain, err := Decode(join(radiotapFlags(0), mac))
	if err != nil {
		t.Fatalf("Decode plain: %v", err)
	}
	// With the FCS left on, its four octets would be read as an element
	// header and the beacon's final element lost.
	withFCS, err := Decode(join(radiotapFlags(radiotapFlagFCS), mac, []byte{0xde, 0xad, 0xbe, 0xef}))
	if err != nil {
		t.Fatalf("Decode with FCS: %v", err)
	}
	if !reflect.DeepEqual(withFCS.BSS, plain.BSS) {
		t.Errorf("BSS with FCS stripped = %+v, want %+v", withFCS.BSS, plain.BSS)
	}
	bad, err := Decode(join(radiotapFlags(radiotapFlagFCS|radiotapFlagBadFCS), mac, []byte{0, 0, 0, 0}))
	if err != nil || !bad.Radio.BadFCS {
		t.Errorf("bad-FCS flag not reported: err=%v radio=%+v", err, bad.Radio)
	}
	if _, err := Decode(join(radiotapFlags(radiotapFlagFCS), []byte{0x80, 0})); !errors.Is(err, ErrMalformed) {
		t.Errorf("frame shorter than its FCS: err = %v, want ErrMalformed", err)
	}
}

func TestDecodeKinds(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		mac       []byte
		kind      Kind
		rx, tx, b net.HardwareAddr
		hasBSS    bool
	}{
		{"probe response", join(header(0x50, 0, staMAC, apMAC, apMAC), beaconBody(0, ie(ieSSID, 'x'))),
			KindProbeResponse, staMAC, apMAC, apMAC, true},
		{"beacon with +HTC", join(header(0x80, flagOrder, bcastMAC, apMAC, apMAC), make([]byte, htControlLen),
			beaconBody(0, ie(ieSSID, 'x'))), KindBeacon, bcastMAC, apMAC, apMAC, true},
		{"beacon truncated before fixed parameters", join(header(0x80, 0, bcastMAC, apMAC, apMAC), make([]byte, 4)),
			KindBeacon, bcastMAC, apMAC, apMAC, false},
		{"probe request", header(0x40, 0, bcastMAC, staMAC, bcastMAC), KindProbeRequest, bcastMAC, staMAC, bcastMAC, false},
		{"assoc request", header(0x00, 0, apMAC, staMAC, apMAC), KindAssocRequest, apMAC, staMAC, apMAC, false},
		{"assoc response", header(0x10, 0, staMAC, apMAC, apMAC), KindAssocResponse, staMAC, apMAC, apMAC, false},
		{"reassoc request", header(0x20, 0, apMAC, staMAC, apMAC), KindReassocRequest, apMAC, staMAC, apMAC, false},
		{"reassoc response", header(0x30, 0, staMAC, apMAC, apMAC), KindReassocResponse, staMAC, apMAC, apMAC, false},
		{"disassoc", header(0xa0, 0, staMAC, apMAC, apMAC), KindDisassoc, staMAC, apMAC, apMAC, false},
		{"auth", header(0xb0, 0, apMAC, staMAC, apMAC), KindAuth, apMAC, staMAC, apMAC, false},
		{"deauth", header(0xc0, 0, staMAC, apMAC, apMAC), KindDeauth, staMAC, apMAC, apMAC, false},
		{"action", header(0xd0, 0, staMAC, apMAC, apMAC), KindAction, staMAC, apMAC, apMAC, false},
		{"action no ack", header(0xe0, 0, staMAC, apMAC, apMAC), KindAction, staMAC, apMAC, apMAC, false},
		{"timing advertisement", header(0x60, 0, staMAC, apMAC, apMAC), KindOther, staMAC, apMAC, apMAC, false},
		{"QoS data", header(0x88, flagToDS, apMAC, staMAC, bcastMAC), KindData, apMAC, staMAC, bcastMAC, false},
		{"ACK", []byte{0xd4, 0, 0, 0, 2, 0, 0, 0, 0, 1}, KindOther, staMAC, nil, nil, false},
		{"RTS", join([]byte{0xb4, 0, 0, 0}, apMAC, staMAC), KindOther, apMAC, staMAC, nil, false},
		{"RTS truncated", join([]byte{0xb4, 0, 0, 0}, apMAC), KindOther, apMAC, nil, nil, false},
		{"extension frame", []byte{0x0c, 0, 0, 0, 0, 0, 0, 0, 0, 0}, KindOther, nil, nil, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, err := Decode(join(radiotapEmpty(), tt.mac))
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if f.Kind != tt.kind || (f.BSS != nil) != tt.hasBSS {
				t.Errorf("kind = %v, BSS = %v; want %v, BSS %v", f.Kind, f.BSS != nil, tt.kind, tt.hasBSS)
			}
			if f.Receiver.String() != tt.rx.String() || f.Transmitter.String() != tt.tx.String() ||
				f.BSSID.String() != tt.b.String() {
				t.Errorf("addresses = %s/%s/%s, want %s/%s/%s", f.Receiver, f.Transmitter, f.BSSID, tt.rx, tt.tx, tt.b)
			}
			if f.Radio != (Radio{}) {
				t.Errorf("Radio = %+v, want zero from an empty radiotap header", f.Radio)
			}
		})
	}
}

// TestDecodeBandFromRadiotap: a legacy OFDM beacon received on 5 GHz is
// 802.11a, which only the radiotap frequency can tell from 802.11g.
func TestDecodeBandFromRadiotap(t *testing.T) {
	t.Parallel()
	rt5GHz := []byte{0, 0, 12, 0, 0x08, 0, 0, 0, 0x3c, 0x14, 0x40, 0x01} // channel 5180 MHz
	f, err := Decode(join(rt5GHz, header(0x80, 0, bcastMAC, apMAC, apMAC), beaconBody(0, ratesOFDM())))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if f.Radio.Band != Band5GHz || f.Radio.Channel != 36 || f.BSS.Standard != Standard80211a {
		t.Errorf("band/channel/standard = %v/%d/%v, want 5 GHz/36/802.11a", f.Radio.Band, f.Radio.Channel, f.BSS.Standard)
	}
}

func TestDecodeFlags(t *testing.T) {
	t.Parallel()
	f, err := Decode(join(radiotapEmpty(), header(0x08, flagToDS|flagFromDS|flagRetry|flagProtected, apMAC, apMAC, staMAC)))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if !f.ToDS || !f.FromDS || !f.Retry || !f.Protected {
		t.Errorf("flags = %+v, want all set", f)
	}
}

func TestDecodeRejectsMalformed(t *testing.T) {
	t.Parallel()
	tests := map[string][]byte{
		"empty":                      nil,
		"radiotap only":              radiotapEmpty(),
		"radiotap version 1":         join([]byte{1, 0, 8, 0, 0, 0, 0, 0}, header(0x80, 0, bcastMAC, apMAC, apMAC)),
		"protocol version 1":         join(radiotapEmpty(), header(0x81, 0, bcastMAC, apMAC, apMAC)),
		"management header cut":      join(radiotapEmpty(), header(0x80, 0, bcastMAC, apMAC, apMAC)[:20]),
		"data header cut":            join(radiotapEmpty(), header(0x08, 0, bcastMAC, apMAC, apMAC)[:23]),
		"shorter than a control hdr": join(radiotapEmpty(), []byte{0xd4, 0, 0, 0, 1}),
	}
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if f, err := Decode(in); !errors.Is(err, ErrMalformed) || f != nil {
				t.Errorf("Decode = %v, %v; want nil, ErrMalformed", f, err)
			}
		})
	}
}

func TestBSSIDOfAndStationOf(t *testing.T) {
	t.Parallel()
	other := net.HardwareAddr{0x02, 0, 0, 0, 0, 3}
	tests := []struct {
		name          string
		f             Frame
		bssid, client net.HardwareAddr
	}{
		{"data to AP", Frame{Kind: KindData, ToDS: true, Receiver: apMAC, Transmitter: staMAC, BSSID: other}, apMAC, staMAC},
		{"data from AP", Frame{Kind: KindData, FromDS: true, Receiver: staMAC, Transmitter: apMAC, BSSID: other}, apMAC, staMAC},
		{"IBSS data", Frame{Kind: KindData, Receiver: staMAC, Transmitter: other, BSSID: apMAC}, apMAC, nil},
		{"WDS data", Frame{Kind: KindData, ToDS: true, FromDS: true, Receiver: apMAC, Transmitter: other}, nil, nil},
		{"assoc request", Frame{Kind: KindAssocRequest, Receiver: apMAC, Transmitter: staMAC, BSSID: apMAC}, apMAC, staMAC},
		{"reassoc response", Frame{Kind: KindReassocResponse, Receiver: staMAC, Transmitter: apMAC, BSSID: apMAC}, apMAC, staMAC},
		{"beacon", Frame{Kind: KindBeacon, Receiver: bcastMAC, Transmitter: apMAC, BSSID: apMAC}, apMAC, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.f.BSSIDOf(); got.String() != tt.bssid.String() {
				t.Errorf("BSSIDOf = %s, want %s", got, tt.bssid)
			}
			if got := tt.f.StationOf(); got.String() != tt.client.String() {
				t.Errorf("StationOf = %s, want %s", got, tt.client)
			}
		})
	}
}

func TestBandAndChannel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		freq    int
		band    Band
		channel int
	}{
		{2412, Band24GHz, 1}, {2437, Band24GHz, 6}, {2472, Band24GHz, 13}, {2484, Band24GHz, 14},
		{5180, Band5GHz, 36}, {5825, Band5GHz, 165}, {5895, Band5GHz, 179},
		{5935, Band6GHz, 2}, {5955, Band6GHz, 1}, {6135, Band6GHz, 37}, {7115, Band6GHz, 233},
		{0, BandUnknown, 0}, {2400, BandUnknown, 0}, {5000, BandUnknown, 0}, {7200, BandUnknown, 0}, {-1, BandUnknown, 0},
	}
	for _, tt := range tests {
		if band, ch := BandAndChannel(tt.freq); band != tt.band || ch != tt.channel {
			t.Errorf("BandAndChannel(%d) = %v/%d, want %v/%d", tt.freq, band, ch, tt.band, tt.channel)
		}
	}
}

func TestStrings(t *testing.T) {
	t.Parallel()
	for k := KindOther; k <= KindData+1; k++ {
		if k.String() == "" {
			t.Errorf("Kind(%d) has no name", k)
		}
		if k.IsManagement() != (k >= KindBeacon && k <= KindAction) {
			t.Errorf("Kind(%d).IsManagement() = %v", k, k.IsManagement())
		}
	}
	if KindData+1 != Kind(13) || Kind(13).String() != "other" {
		t.Error("an unknown kind should name itself other")
	}
	for s := StandardUnknown; s <= Standard80211be+1; s++ {
		if s.String() == "" {
			t.Errorf("Standard(%d) has no name", s)
		}
	}
	if Standard80211be.String() != "802.11be (Wi-Fi 7)" || Standard(99).String() != "Unknown" {
		t.Error("standard labels changed")
	}
	for b := BandUnknown; b <= Band6GHz+1; b++ {
		if b.String() == "" {
			t.Errorf("Band(%d) has no name", b)
		}
	}
	if Band6GHz.String() != "6 GHz" || Band(9).String() != "Unknown" {
		t.Error("band labels changed")
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(mustHex(f, realBeaconFrame))
	f.Add(join(radiotapFlags(radiotapFlagFCS), header(0x80, flagOrder, bcastMAC, apMAC, apMAC), beaconBody(0x10, rsnIE(0, AKMSAE))))
	f.Add(join([]byte{0, 0, 16, 0, 0x01, 0, 0, 0x80, 0x01, 0, 0, 0}, header(0x08, 3, apMAC, staMAC, apMAC)))
	f.Add(join(radiotapEmpty(), []byte{0xb4, 0, 0, 0}, apMAC, staMAC))
	f.Fuzz(func(t *testing.T, data []byte) {
		fr, err := Decode(data)
		if (err == nil) == (fr == nil) {
			t.Fatalf("Decode = %v, %v: want exactly one of frame or error", fr, err)
		}
		if err != nil && !errors.Is(err, ErrMalformed) {
			t.Fatalf("unexpected error %v", err)
		}
		if fr != nil {
			_, _ = fr.BSSIDOf(), fr.StationOf()
		}
	})
}

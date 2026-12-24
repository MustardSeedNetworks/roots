// SPDX-License-Identifier: BUSL-1.1

package nl80211

import (
	"bytes"
	"context"
	"os"
	"slices"
	"syscall"
	"testing"

	"github.com/mdlayher/genetlink"
	"github.com/mdlayher/netlink"
)

type testChannel struct {
	mhz      uint32
	disabled bool
}

// radioPart is one part of the kernel's description of a radio, with the
// channels of band. A real one carries flags and power beside the frequency.
func radioPart(t testing.TB, wiphy uint32, band uint16, channels ...testChannel) []byte {
	return encode(t, func(ae *netlink.AttributeEncoder) {
		ae.Uint32(attrWiphy, wiphy)
		ae.Nested(attrWiphyBands, func(bands *netlink.AttributeEncoder) error {
			bands.Nested(band, func(b *netlink.AttributeEncoder) error {
				b.Uint32(2, 0)
				b.Nested(bandFreqs, func(list *netlink.AttributeEncoder) error {
					for i, ch := range channels {
						list.Nested(uint16(i), func(c *netlink.AttributeEncoder) error {
							c.Uint32(freqMHz, ch.mhz)
							c.Flag(freqDisabled, ch.disabled)
							c.Flag(3, true)
							return nil
						})
					}
					return nil
				})
				return nil
			})
			return nil
		})
	})
}

func TestFrequencies(t *testing.T) {
	other := encode(t, func(ae *netlink.AttributeEncoder) { ae.Uint32(attrWiphy, 1) })
	tests := []struct {
		name     string
		replies  [][]byte
		replyErr error
		want     []uint32
		wantErr  error
	}{
		{
			name: "enabled channels of every part",
			replies: [][]byte{
				radioPart(t, 1, 0, testChannel{mhz: 2412}, testChannel{mhz: 2484, disabled: true}),
				other,
				radioPart(t, 1, 1, testChannel{mhz: 5180}),
				radioPart(t, 1, 1, testChannel{mhz: 5260}),
				radioPart(t, 0, 0, testChannel{mhz: 2437}),
			},
			want: []uint32{2412, 5180, 5260},
		},
		{name: "none", replies: [][]byte{other}},
		{name: "a channel without its frequency", replies: [][]byte{radioPart(t, 1, 0, testChannel{})}},
		{name: "dump fails", replyErr: syscall.EIO, wantErr: syscall.EIO},
		{name: "malformed", replies: [][]byte{{1}}, wantErr: errAny},
		{
			name: "short frequency",
			replies: [][]byte{encode(t, func(ae *netlink.AttributeEncoder) {
				ae.Uint32(attrWiphy, 1)
				ae.Nested(attrWiphyBands, func(b *netlink.AttributeEncoder) error {
					b.Nested(0, func(b *netlink.AttributeEncoder) error {
						b.Nested(bandFreqs, func(b *netlink.AttributeEncoder) error {
							b.Nested(0, func(b *netlink.AttributeEncoder) error { b.Uint16(freqMHz, 2412); return nil })
							return nil
						})
						return nil
					})
					return nil
				})
			})},
			wantErr: errAny,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &fakeConn{reply: func(genetlink.Message) ([]genetlink.Message, error) {
				var msgs []genetlink.Message
				for _, data := range tt.replies {
					msgs = append(msgs, genetlink.Message{Data: data})
				}
				return msgs, tt.replyErr
			}}
			got, err := testClient(cmd, nil).Frequencies(context.Background(), 1)
			assertErr(t, err, tt.wantErr)
			if !slices.Equal(got, tt.want) {
				t.Errorf("Frequencies = %v, want %v", got, tt.want)
			}
			wantAttrs := encode(t, func(ae *netlink.AttributeEncoder) {
				ae.Uint32(attrWiphy, 1)
				ae.Flag(attrSplitWiphyDump, true)
			})
			req := cmd.requests[0]
			if req.Header.Command != cmdGetWiphy || !bytes.Equal(req.Data, wantAttrs) || cmd.flags[0] != netlink.Request|netlink.Dump {
				t.Errorf("request = %+v, flags %v", req, cmd.flags[0])
			}
		})
	}
}

func TestTuneMonitor(t *testing.T) {
	ctx := context.Background()
	cmd := radio(t, nil)
	assertErr(t, testClient(cmd, nil).TuneMonitor(ctx, testMonitor, 5180), nil)
	wantAttrs := encode(t, func(ae *netlink.AttributeEncoder) {
		ae.Uint32(attrIfindex, testMonitor.Index)
		ae.Uint32(attrWiphyFreq, 5180)
	})
	reqs, flags := cmd.changes()
	if len(reqs) != 1 || reqs[0].Header.Command != cmdSetChannel || !bytes.Equal(reqs[0].Data, wantAttrs) ||
		flags[0] != netlink.Request|netlink.Acknowledge {
		t.Errorf("changes = %+v, flags %v", reqs, flags)
	}

	for name, ifi := range map[string]Interface{
		"managed interface": testManaged,
		"another index":     {Index: 8, Name: "mon0", Wiphy: 1, Type: IfTypeMonitor},
	} {
		cmd := radio(t, nil)
		assertErr(t, testClient(cmd, nil).TuneMonitor(ctx, ifi, 5180), ErrNoSuchDevice)
		if reqs, _ := cmd.changes(); len(reqs) != 0 {
			t.Errorf("%s: sent %+v", name, reqs)
		}
	}
	assertErr(t, testClient(radio(t, syscall.EPERM), nil).TuneMonitor(ctx, testMonitor, 5180), os.ErrPermission)
	unreadable := &fakeConn{reply: func(genetlink.Message) ([]genetlink.Message, error) { return nil, syscall.EIO }}
	assertErr(t, testClient(unreadable, nil).TuneMonitor(ctx, testMonitor, 5180), syscall.EIO)
}

func FuzzParseFrequencies(f *testing.F) {
	f.Add(radioPart(f, 1, 0, testChannel{mhz: 2412}, testChannel{mhz: 2484, disabled: true}))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		wiphy, freqs, err := parseFrequencies(data)
		if err != nil && (wiphy != 0 || freqs != nil) {
			t.Fatalf("error %v returned with radio %d, %v", err, wiphy, freqs)
		}
		if slices.Contains(freqs, 0) {
			t.Fatal("a channel without a frequency is listed")
		}
	})
}

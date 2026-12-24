// SPDX-License-Identifier: BUSL-1.1

package nl80211

import (
	"context"
	"fmt"
	"slices"

	"github.com/mdlayher/netlink"
)

// Frequencies lists the channels radio wiphy may listen on, as centre
// frequencies in MHz in the kernel's order. It leaves out those the card or
// the regulatory domain in force disables. Channels on which the card may not
// transmit first (radar, no initiated radiation) are in it: listening is
// allowed there.
func (c *Client) Frequencies(ctx context.Context, wiphy uint32) ([]uint32, error) {
	ae := netlink.NewAttributeEncoder()
	ae.Uint32(attrWiphy, wiphy)
	// Without it the kernel leaves out the bands added since, 6 GHz among them,
	// for the sake of programs that cannot read an answer in parts.
	ae.Flag(attrSplitWiphyDump, true)
	attrs, err := ae.Encode()
	if err != nil {
		return nil, fmt.Errorf("nl80211: encode radio request: %w", err)
	}
	msgs, err := c.execute(ctx, cmdGetWiphy, attrs, netlink.Dump)
	if err != nil {
		return nil, fmt.Errorf("nl80211: read radio %d: %w", wiphy, err)
	}
	var found []uint32
	for _, m := range msgs {
		of, freqs, err := parseFrequencies(m.Data)
		if err != nil {
			return nil, fmt.Errorf("nl80211: decode radio %d: %w", wiphy, err)
		}
		if of == wiphy {
			found = append(found, freqs...)
		}
	}
	return found, nil
}

// TuneMonitor puts a monitor interface, and with it its radio, on the 20 MHz
// channel centred on mhz. It sends nothing over the air. The interface must be
// up and the radio's other interfaces down. As with [Client.DeleteMonitor],
// anything but the monitor interface described fails as [ErrNoSuchDevice].
func (c *Client) TuneMonitor(ctx context.Context, ifi Interface, mhz uint32) error {
	present, err := c.Interfaces(ctx)
	if err != nil {
		return err
	}
	if ifi.Type != IfTypeMonitor || !slices.Contains(present, ifi) {
		return fmt.Errorf("nl80211: tune monitor interface %q: %w", ifi.Name, ErrNoSuchDevice)
	}
	ae := netlink.NewAttributeEncoder()
	ae.Uint32(attrIfindex, ifi.Index)
	ae.Uint32(attrWiphyFreq, mhz)
	attrs, err := ae.Encode()
	if err != nil {
		return fmt.Errorf("nl80211: encode channel: %w", err)
	}
	if _, err := c.execute(ctx, cmdSetChannel, attrs, netlink.Acknowledge); err != nil {
		return fmt.Errorf("nl80211: tune %s to %d MHz: %w", ifi.Name, mhz, err)
	}
	return nil
}

// parseFrequencies decodes one part of an NL80211_CMD_GET_WIPHY dump: the
// radio it is about and the enabled channels in it, often none.
func parseFrequencies(data []byte) (uint32, []uint32, error) {
	ad, err := netlink.NewAttributeDecoder(data)
	if err != nil {
		return 0, nil, err
	}
	var (
		wiphy uint32
		freqs []uint32
	)
	for ad.Next() {
		switch ad.Type() {
		case attrWiphy:
			wiphy = ad.Uint32()
		case attrWiphyBands:
			// Bands, then a band's attributes, then its channels.
			ad.Nested(eachNested(eachAttr(bandFreqs, eachNested(func(ch *netlink.AttributeDecoder) error {
				var (
					mhz      uint32
					disabled bool
				)
				for ch.Next() {
					switch ch.Type() {
					case freqMHz:
						mhz = ch.Uint32()
					case freqDisabled:
						disabled = true
					}
				}
				if mhz != 0 && !disabled {
					freqs = append(freqs, mhz)
				}
				return nil
			}))))
		}
	}
	if err := ad.Err(); err != nil {
		return 0, nil, err
	}
	return wiphy, freqs, nil
}

type decodeFunc = func(*netlink.AttributeDecoder) error

// eachNested runs f on every member of a nested array.
func eachNested(f decodeFunc) decodeFunc {
	return func(ad *netlink.AttributeDecoder) error {
		for ad.Next() {
			ad.Nested(f)
		}
		return nil
	}
}

// eachAttr runs f on the nested attributes of type want.
func eachAttr(want uint16, f decodeFunc) decodeFunc {
	return func(ad *netlink.AttributeDecoder) error {
		for ad.Next() {
			if ad.Type() == want {
				ad.Nested(f)
			}
		}
		return nil
	}
}

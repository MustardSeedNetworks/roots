// SPDX-License-Identifier: BUSL-1.1

package nl80211

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/mdlayher/genetlink"
	"github.com/mdlayher/netlink"
)

const (
	// maxNameLen is the kernel's IFNAMSIZ without the terminating NUL.
	maxNameLen = 15

	// removeWait bounds the removal of a half-made monitor interface.
	removeWait = 5 * time.Second
)

// P2PDevice is a radio's Wi-Fi Direct device. It has no network interface, so
// [Client.Interfaces] leaves it out; wpa_supplicant creates one on radios that
// offer it, and NetworkManager lists it as p2p-dev-<interface>.
type P2PDevice struct {
	// ID is the kernel's wireless device identifier.
	ID uint64
	// Wiphy is the index of the radio it lives on.
	Wiphy uint32
}

// P2PDevices lists the Wi-Fi Direct devices of every radio.
func (c *Client) P2PDevices(ctx context.Context) ([]P2PDevice, error) {
	msgs, err := c.execute(ctx, cmdGetInterface, nil, netlink.Dump)
	if err != nil {
		return nil, fmt.Errorf("nl80211: list P2P devices: %w", err)
	}
	var found []P2PDevice
	for _, m := range msgs {
		dev, ok, err := parseP2PDevice(m.Data)
		if err != nil {
			return nil, fmt.Errorf("nl80211: decode P2P device: %w", err)
		}
		if ok {
			found = append(found, dev)
		}
	}
	return found, nil
}

// StopP2PDevice pauses a Wi-Fi Direct device. A running one holds the radio's
// channel, and a monitor interface beside it then hears nothing on some cards.
// It stays listed, so wpa_supplicant and NetworkManager keep their hold on it
// and [Client.StartP2PDevice] resumes it; deleting it would lose it until the
// network manager starts over. The kernel does not list which state a device is
// in, but stopping one that is stopped already fails with [syscall.ENETDOWN].
//
// A device the radio no longer has fails as [ErrNoSuchDevice]. It needs
// CAP_NET_ADMIN, as every change here does; without it the error satisfies
// errors.Is(err, os.ErrPermission).
func (c *Client) StopP2PDevice(ctx context.Context, dev P2PDevice) error {
	if err := c.commandP2P(ctx, cmdStopP2PDevice, dev); err != nil {
		return fmt.Errorf("nl80211: stop P2P device %#x on radio %d: %w", dev.ID, dev.Wiphy, err)
	}
	return nil
}

// StartP2PDevice resumes a device [Client.StopP2PDevice] paused.
func (c *Client) StartP2PDevice(ctx context.Context, dev P2PDevice) error {
	if err := c.commandP2P(ctx, cmdStartP2PDevice, dev); err != nil {
		return fmt.Errorf("nl80211: start P2P device %#x on radio %d: %w", dev.ID, dev.Wiphy, err)
	}
	return nil
}

func (c *Client) commandP2P(ctx context.Context, cmd uint8, dev P2PDevice) error {
	present, err := c.P2PDevices(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(present, dev) {
		return ErrNoSuchDevice
	}
	ae := netlink.NewAttributeEncoder()
	ae.Uint64(attrWdev, dev.ID)
	attrs, err := ae.Encode()
	if err != nil {
		return err
	}
	_, err = c.execute(ctx, cmd, attrs, netlink.Acknowledge)
	return err
}

// AddMonitor creates a monitor interface called name on radio wiphy and
// returns it. It is created down. The radio's managed interface keeps its
// type, and has to be down for the monitor interface to change channel. The
// kernel's default flags apply, so control frames may be missing.
//
// A name a wireless interface already has fails as os.ErrExist. When AddMonitor
// fails after the kernel may have made the interface, it removes it again, also
// after ctx ended; an error from that removal is part of the one it returns.
func (c *Client) AddMonitor(ctx context.Context, wiphy uint32, name string) (Interface, error) {
	made, err := c.addMonitor(ctx, wiphy, name)
	if err != nil {
		return Interface{}, fmt.Errorf("nl80211: add monitor interface %q: %w", name, err)
	}
	return made, nil
}

func (c *Client) addMonitor(ctx context.Context, wiphy uint32, name string) (Interface, error) {
	if !validName(name) {
		return Interface{}, errors.New("not a valid interface name")
	}
	// The removal below goes by name, so the name must be nobody's before.
	present, err := c.Interfaces(ctx)
	if err != nil {
		return Interface{}, err
	}
	if slices.ContainsFunc(present, func(ifi Interface) bool { return ifi.Name == name }) {
		return Interface{}, os.ErrExist
	}

	ae := netlink.NewAttributeEncoder()
	ae.Uint32(attrWiphy, wiphy)
	ae.String(attrIfname, name)
	ae.Uint32(attrIftype, uint32(IfTypeMonitor))
	attrs, err := ae.Encode()
	if err != nil {
		return Interface{}, err
	}
	// No acknowledgement: the kernel answers this command with the interface
	// it made. An acknowledgement as well would stay unread on the socket and
	// fail the next command as a mismatched reply.
	msgs, err := c.execute(ctx, cmdNewInterface, attrs, 0)
	if refused(err) {
		return Interface{}, err
	}
	var made Interface
	if err == nil {
		made, err = onlyInterface(msgs)
	}
	want := Interface{Index: made.Index, Name: name, Wiphy: wiphy, Type: IfTypeMonitor}
	if err == nil && made != want {
		err = fmt.Errorf("the kernel answered with %+v", made)
	}
	if err != nil {
		return Interface{}, errors.Join(err, c.removeHalfMade(ctx, wiphy, name))
	}
	return made, nil
}

// refused reports whether err is the kernel's own answer to a command, after
// which nothing was made. ENOBUFS is the socket's: it lost the answer.
func refused(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && !errors.Is(errno, syscall.ENOBUFS)
}

// removeHalfMade deletes the monitor interface an unanswered AddMonitor may
// have left. It works on a socket of its own, since the late answer may still
// be waiting on the client's, and in a time of its own, since the caller's may
// be what ran out.
func (c *Client) removeHalfMade(ctx context.Context, wiphy uint32, name string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeWait)
	defer cancel()
	conn, err := c.dial()
	if err != nil {
		return fmt.Errorf("look for a half-made one: %w", err)
	}
	fresh := &Client{conn: conn, family: c.family, dial: c.dial}
	defer func() { _ = fresh.Close() }()
	present, err := fresh.Interfaces(ctx)
	if err != nil {
		return fmt.Errorf("look for a half-made one: %w", err)
	}
	for _, ifi := range present {
		if ifi == (Interface{Index: ifi.Index, Name: name, Wiphy: wiphy, Type: IfTypeMonitor}) {
			return fresh.deleteInterface(ctx, ifi.Index)
		}
	}
	return nil
}

func onlyInterface(msgs []genetlink.Message) (Interface, error) {
	for _, m := range msgs {
		if ifi, ok, err := parseInterface(m.Data); ok || err != nil {
			return ifi, err
		}
	}
	return Interface{}, errors.New("the kernel did not name the new interface")
}

// validName applies the kernel's rules for an interface name, and refuses the
// percent sign it would expand to a number.
func validName(name string) bool {
	return name != "" && len(name) <= maxNameLen && name != "." && name != ".." &&
		!strings.ContainsFunc(name, func(r rune) bool {
			return unicode.IsSpace(r) || strings.ContainsRune("\x00/:%", r)
		})
}

// DeleteMonitor removes a monitor interface. The radio must still have ifi as
// described, by index, name, radio and type; anything else, a managed
// interface above all, fails as [ErrNoSuchDevice] and nothing is sent.
func (c *Client) DeleteMonitor(ctx context.Context, ifi Interface) error {
	present, err := c.Interfaces(ctx)
	if err != nil {
		return err
	}
	if ifi.Type != IfTypeMonitor || !slices.Contains(present, ifi) {
		return fmt.Errorf("nl80211: delete monitor interface %q: %w", ifi.Name, ErrNoSuchDevice)
	}
	return c.deleteInterface(ctx, ifi.Index)
}

// deleteInterface removes any wireless interface, the user's own included, so
// its callers check what ifindex is.
func (c *Client) deleteInterface(ctx context.Context, ifindex uint32) error {
	ae := netlink.NewAttributeEncoder()
	ae.Uint32(attrIfindex, ifindex)
	attrs, err := ae.Encode()
	if err != nil {
		return fmt.Errorf("nl80211: encode interface: %w", err)
	}
	if _, err := c.execute(ctx, cmdDelInterface, attrs, netlink.Acknowledge); err != nil {
		return fmt.Errorf("nl80211: delete interface %d: %w", ifindex, err)
	}
	return nil
}

// parseP2PDevice decodes one NL80211_CMD_GET_INTERFACE reply. ok is false for
// any other kind of interface, and for a device that lacks its identifier or
// its radio: read as zero, either would name another device.
func parseP2PDevice(data []byte) (P2PDevice, bool, error) {
	ad, err := netlink.NewAttributeDecoder(data)
	if err != nil {
		return P2PDevice{}, false, err
	}
	var (
		dev  P2PDevice
		kind IfType

		hasID, hasWiphy bool
	)
	for ad.Next() {
		switch ad.Type() {
		case attrWdev:
			dev.ID, hasID = ad.Uint64(), true
		case attrIftype:
			kind = IfType(ad.Uint32())
		case attrWiphy:
			dev.Wiphy, hasWiphy = ad.Uint32(), true
		}
	}
	if err := ad.Err(); err != nil {
		return P2PDevice{}, false, err
	}
	if kind != IfTypeP2PDevice || !hasID || !hasWiphy {
		return P2PDevice{}, false, nil
	}
	return dev, true, nil
}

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

const testWdev = 0x100000038

// p2pReply is the kernel's description of testWdev on radio 1, without the
// attribute omit.
func p2pReply(t testing.TB, omit uint16) []byte {
	return encode(t, func(ae *netlink.AttributeEncoder) {
		if omit != attrWiphy {
			ae.Uint32(attrWiphy, 1)
		}
		if omit != attrIftype {
			ae.Uint32(attrIftype, uint32(IfTypeP2PDevice))
		}
		if omit != attrWdev {
			ae.Uint64(attrWdev, testWdev)
		}
	})
}

func interfaceReply(t testing.TB, ifi Interface) []byte {
	return encode(t, func(ae *netlink.AttributeEncoder) {
		ae.Uint32(attrIfindex, ifi.Index)
		ae.String(attrIfname, ifi.Name)
		ae.Uint32(attrIftype, uint32(ifi.Type))
		ae.Uint32(attrWiphy, ifi.Wiphy)
	})
}

// changes returns the requests that change something, with their flags.
func (f *fakeConn) changes() ([]genetlink.Message, []netlink.HeaderFlags) {
	var (
		reqs  []genetlink.Message
		flags []netlink.HeaderFlags
	)
	for i, req := range f.requests {
		if req.Header.Command != cmdGetInterface {
			reqs, flags = append(reqs, req), append(flags, f.flags[i])
		}
	}
	return reqs, flags
}

func TestP2PDevices(t *testing.T) {
	station := encode(t, func(ae *netlink.AttributeEncoder) {
		ae.Uint32(attrIfindex, testIfindex)
		ae.Uint32(attrIftype, uint32(IfTypeStation))
		ae.Uint64(attrWdev, 1)
	})
	p2p := p2pReply(t, 0)
	tests := []struct {
		name     string
		replies  [][]byte
		replyErr error
		want     []P2PDevice
		wantErr  error
	}{
		{name: "only P2P devices", replies: [][]byte{station, p2p}, want: []P2PDevice{{ID: testWdev, Wiphy: 1}}},
		{name: "none", replies: [][]byte{station}},
		{name: "no identifier", replies: [][]byte{p2pReply(t, attrWdev)}},
		{name: "no radio", replies: [][]byte{p2pReply(t, attrWiphy)}},
		{name: "no type", replies: [][]byte{p2pReply(t, attrIftype)}},
		{name: "short identifier", replies: [][]byte{append(p2pReply(t, attrWdev), 6, 0, attrWdev, 0, 1, 2, 0, 0)}, wantErr: errAny},
		{name: "dump fails", replyErr: syscall.EIO, wantErr: syscall.EIO},
		{name: "malformed reply", replies: [][]byte{{1}}, wantErr: errAny},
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
			got, err := testClient(cmd, nil).P2PDevices(context.Background())
			assertErr(t, err, tt.wantErr)
			if !slices.Equal(got, tt.want) {
				t.Errorf("P2PDevices = %+v, want %+v", got, tt.want)
			}
		})
	}
}

var (
	testManaged = Interface{Index: testIfindex, Name: "wlan0", Wiphy: 1, Type: IfTypeStation}
	testMonitor = Interface{Index: 9, Name: "mon0", Wiphy: 1, Type: IfTypeMonitor}
	testP2P     = P2PDevice{ID: testWdev, Wiphy: 1}
)

// radio answers a listing with wlan0, mon0 and the P2P device, and any change
// with changeErr.
func radio(t testing.TB, changeErr error) *fakeConn {
	return &fakeConn{reply: func(req genetlink.Message) ([]genetlink.Message, error) {
		if req.Header.Command != cmdGetInterface {
			return nil, changeErr
		}
		return []genetlink.Message{
			{Data: interfaceReply(t, testManaged)},
			{Data: interfaceReply(t, testMonitor)},
			{Data: p2pReply(t, 0)},
		}, nil
	}}
}

// TestChanges checks what each change sends, and that a refusal is reported
// as the kernel gave it.
func TestChanges(t *testing.T) {
	ctx := context.Background()
	wdev := encode(t, func(ae *netlink.AttributeEncoder) { ae.Uint64(attrWdev, testWdev) })
	tests := []struct {
		name      string
		call      func(*Client) error
		wantCmd   uint8
		wantAttrs []byte
	}{
		{
			name:    "stop P2P device",
			call:    func(c *Client) error { return c.StopP2PDevice(ctx, testP2P) },
			wantCmd: cmdStopP2PDevice, wantAttrs: wdev,
		},
		{
			name:    "start P2P device",
			call:    func(c *Client) error { return c.StartP2PDevice(ctx, testP2P) },
			wantCmd: cmdStartP2PDevice, wantAttrs: wdev,
		},
		{
			name:      "delete monitor interface",
			call:      func(c *Client) error { return c.DeleteMonitor(ctx, testMonitor) },
			wantCmd:   cmdDelInterface,
			wantAttrs: encode(t, func(ae *netlink.AttributeEncoder) { ae.Uint32(attrIfindex, testMonitor.Index) }),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := radio(t, nil)
			assertErr(t, tt.call(testClient(cmd, nil)), nil)
			reqs, flags := cmd.changes()
			if len(reqs) != 1 || reqs[0].Header.Command != tt.wantCmd || !bytes.Equal(reqs[0].Data, tt.wantAttrs) ||
				flags[0] != netlink.Request|netlink.Acknowledge {
				t.Errorf("changes = %+v, flags %v", reqs, flags)
			}
			assertErr(t, tt.call(testClient(radio(t, syscall.EPERM), nil)), os.ErrPermission)

			unreadable := &fakeConn{reply: func(genetlink.Message) ([]genetlink.Message, error) { return nil, syscall.EIO }}
			assertErr(t, tt.call(testClient(unreadable, nil)), syscall.EIO)
		})
	}
}

// TestChangesRefuseAnotherDevice: a description that no longer fits the radio
// sends nothing.
func TestChangesRefuseAnotherDevice(t *testing.T) {
	ctx := context.Background()
	remove := func(change func(*Interface)) func(*Client) error {
		ifi := testMonitor
		change(&ifi)
		return func(c *Client) error { return c.DeleteMonitor(ctx, ifi) }
	}
	otherRadio := P2PDevice{ID: testWdev, Wiphy: 0}
	tests := map[string]func(*Client) error{
		"managed interface": func(c *Client) error { return c.DeleteMonitor(ctx, testManaged) },
		"managed interface called a monitor": remove(func(i *Interface) {
			*i = testManaged
			i.Type = IfTypeMonitor
		}),
		"another index":              remove(func(i *Interface) { i.Index++ }),
		"another name":               remove(func(i *Interface) { i.Name = "mon1" }),
		"another radio":              remove(func(i *Interface) { i.Wiphy = 0 }),
		"stop on another radio":      func(c *Client) error { return c.StopP2PDevice(ctx, otherRadio) },
		"start on another radio":     func(c *Client) error { return c.StartP2PDevice(ctx, otherRadio) },
		"another device on the same": func(c *Client) error { return c.StopP2PDevice(ctx, P2PDevice{ID: 1, Wiphy: 1}) },
	}
	for name, call := range tests {
		t.Run(name, func(t *testing.T) {
			cmd := radio(t, nil)
			assertErr(t, call(testClient(cmd, nil)), ErrNoSuchDevice)
			if reqs, _ := cmd.changes(); len(reqs) != 0 {
				t.Errorf("sent %+v", reqs)
			}
		})
	}
}

// TestAddMonitor: before holds what the radio has when asked first, and after
// what a second socket finds once the command failed.
func TestAddMonitor(t *testing.T) {
	made := []genetlink.Message{{Data: interfaceReply(t, testMonitor)}}
	answer := func(change func(*Interface)) []genetlink.Message {
		ifi := testMonitor
		change(&ifi)
		return []genetlink.Message{{Data: interfaceReply(t, ifi)}}
	}
	otherRadio := testMonitor
	otherRadio.Wiphy = 0
	tests := []struct {
		name     string
		before   []Interface
		reply    []genetlink.Message
		replyErr error
		after    []Interface
		wantErr  error
		// wantSent and wantRemoved: whether the interface was asked for, and
		// whether the half-made one was deleted.
		wantSent    bool
		wantRemoved bool
	}{
		{name: "returns the new interface", before: []Interface{testManaged}, reply: made, wantSent: true},
		{name: "name in use", before: []Interface{testMonitor}, wantErr: os.ErrExist},
		{name: "refused", replyErr: syscall.EPERM, after: []Interface{testMonitor}, wantErr: os.ErrPermission, wantSent: true},
		{name: "no monitor mode", replyErr: syscall.EOPNOTSUPP, wantErr: syscall.EOPNOTSUPP, wantSent: true},
		{name: "empty answer", after: []Interface{testManaged, testMonitor}, wantErr: errAny, wantSent: true, wantRemoved: true},
		{
			name: "malformed answer", reply: []genetlink.Message{{Data: []byte{1}}},
			after: []Interface{testMonitor}, wantErr: errAny, wantSent: true, wantRemoved: true,
		},
		{
			name: "answer names another interface", reply: answer(func(i *Interface) { i.Name = "mon1" }),
			after: []Interface{testMonitor}, wantErr: errAny, wantSent: true, wantRemoved: true,
		},
		{
			name: "answer names another radio", reply: answer(func(i *Interface) { i.Wiphy = 0 }),
			after: []Interface{testMonitor}, wantErr: errAny, wantSent: true, wantRemoved: true,
		},
		{
			name: "answer names another type", reply: answer(func(i *Interface) { i.Type = IfTypeStation }),
			after: []Interface{testMonitor}, wantErr: errAny, wantSent: true, wantRemoved: true,
		},
		{
			name: "answer lost", replyErr: syscall.ENOBUFS,
			after: []Interface{testMonitor}, wantErr: syscall.ENOBUFS, wantSent: true, wantRemoved: true,
		},
		{
			name: "nothing was made", replyErr: os.ErrDeadlineExceeded,
			after: []Interface{testManaged, otherRadio}, wantErr: os.ErrDeadlineExceeded, wantSent: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			listing := func(list []Interface) []genetlink.Message {
				var msgs []genetlink.Message
				for _, ifi := range list {
					msgs = append(msgs, genetlink.Message{Data: interfaceReply(t, ifi)})
				}
				return msgs
			}
			cmd := &fakeConn{reply: func(req genetlink.Message) ([]genetlink.Message, error) {
				if req.Header.Command == cmdGetInterface {
					return listing(tt.before), nil
				}
				return tt.reply, tt.replyErr
			}}
			second := &fakeConn{reply: func(genetlink.Message) ([]genetlink.Message, error) { return listing(tt.after), nil }}
			got, err := testClient(cmd, second).AddMonitor(context.Background(), 1, "mon0")
			assertErr(t, err, tt.wantErr)
			if want := (Interface{}); err != nil && got != want || err == nil && got != testMonitor {
				t.Errorf("AddMonitor = %+v", got)
			}

			wantAttrs := encode(t, func(ae *netlink.AttributeEncoder) {
				ae.Uint32(attrWiphy, 1)
				ae.String(attrIfname, "mon0")
				ae.Uint32(attrIftype, uint32(IfTypeMonitor))
			})
			reqs, flags := cmd.changes()
			if (len(reqs) == 1) != tt.wantSent {
				t.Fatalf("changes = %+v", reqs)
			}
			if tt.wantSent && (reqs[0].Header.Command != cmdNewInterface || !bytes.Equal(reqs[0].Data, wantAttrs) ||
				flags[0] != netlink.Request) {
				t.Errorf("request = %+v, flags %v", reqs[0], flags[0])
			}
			removed, _ := second.changes()
			if (len(removed) == 1 && removed[0].Header.Command == cmdDelInterface) != tt.wantRemoved {
				t.Errorf("clean-up sent %+v, want a removal: %v", removed, tt.wantRemoved)
			}
		})
	}
}

// TestAddMonitorCleansUpAfterItsContextEnded: the removal has a time of its
// own, and one that fails is reported.
func TestAddMonitorCleansUpAfterItsContextEnded(t *testing.T) {
	for _, removeErr := range []error{nil, syscall.EBUSY} {
		ctx, cancel := context.WithCancel(context.Background())
		cmd := &fakeConn{reply: func(req genetlink.Message) ([]genetlink.Message, error) {
			if req.Header.Command == cmdNewInterface {
				cancel()
				return nil, os.ErrDeadlineExceeded
			}
			return nil, nil
		}}
		second := radio(t, removeErr)
		_, err := testClient(cmd, second).AddMonitor(ctx, 1, "mon0")
		assertErr(t, err, context.Canceled)
		if removeErr != nil {
			assertErr(t, err, removeErr)
		}
		if removed, _ := second.changes(); len(removed) != 1 || !second.isClosed() {
			t.Errorf("clean-up sent %+v, closed %v", removed, second.isClosed())
		}
	}
}

func TestAddMonitorReportsACleanUpItCouldNotDo(t *testing.T) {
	cmd := &fakeConn{reply: func(genetlink.Message) ([]genetlink.Message, error) { return nil, nil }}
	c := testClient(cmd, nil)
	c.dial = func() (genlConn, error) { return nil, syscall.EMFILE }
	_, err := c.AddMonitor(context.Background(), 1, "mon0")
	assertErr(t, err, syscall.EMFILE)

	unreadable := &fakeConn{reply: func(genetlink.Message) ([]genetlink.Message, error) { return nil, syscall.EIO }}
	_, err = testClient(cmd, unreadable).AddMonitor(context.Background(), 1, "mon0")
	assertErr(t, err, syscall.EIO)

	_, err = testClient(unreadable, nil).AddMonitor(context.Background(), 1, "mon0")
	assertErr(t, err, syscall.EIO)
}

func TestAddMonitorRefusesABadName(t *testing.T) {
	for _, name := range []string{"", ".", "..", "sixteencharacter", "a b", "a\tb", "a/b", "a:b", "mon%d", "mon\x00"} {
		cmd := radio(t, nil)
		_, err := testClient(cmd, nil).AddMonitor(context.Background(), 1, name)
		assertErr(t, err, errAny)
		if len(cmd.requests) != 0 {
			t.Errorf("%q: sent %+v", name, cmd.requests)
		}
	}
	if !validName("fifteen-letters") {
		t.Error("a name of 15 characters is refused")
	}
}

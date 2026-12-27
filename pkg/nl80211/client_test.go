// SPDX-License-Identifier: BUSL-1.1

package nl80211

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mdlayher/genetlink"
	"github.com/mdlayher/netlink"
)

const (
	testFamilyID = 0x1c
	testGroupID  = 7
	testIfindex  = 4
)

var testFamily = genetlink.Family{
	ID:      testFamilyID,
	Version: 1,
	Name:    familyName,
	Groups:  []genetlink.MulticastGroup{{Name: "config", ID: 6}, {Name: groupScan, ID: testGroupID}},
}

// fakeConn stands in for a generic netlink socket. Requests go to reply;
// Receive delivers notes in order, or recvErr, and otherwise blocks until the
// deadline passes, as the real socket does.
type fakeConn struct {
	family    genetlink.Family
	familyErr error
	silent    bool // GetFamily blocks until the deadline passes
	reply     func(req genetlink.Message) ([]genetlink.Message, error)
	notes     chan []genetlink.Message
	recvErr   error
	joinErr   error
	setErr    error

	mu       sync.Mutex
	requests []genetlink.Message
	flags    []netlink.HeaderFlags
	joined   []uint32
	deadline time.Time
	closed   bool
}

func (f *fakeConn) GetFamily(name string) (genetlink.Family, error) {
	if name != familyName {
		return genetlink.Family{}, os.ErrNotExist
	}
	if f.silent {
		f.mu.Lock()
		deadline := f.deadline
		f.mu.Unlock()
		if deadline.IsZero() {
			select {}
		}
		time.Sleep(time.Until(deadline))
		return genetlink.Family{}, os.ErrDeadlineExceeded
	}
	return f.family, f.familyErr
}

func (f *fakeConn) Execute(m genetlink.Message, family uint16, flags netlink.HeaderFlags) ([]genetlink.Message, error) {
	f.mu.Lock()
	f.requests = append(f.requests, m)
	f.flags = append(f.flags, flags)
	f.mu.Unlock()
	if family != testFamilyID {
		return nil, syscall.ENOENT
	}
	return f.reply(m)
}

func (f *fakeConn) Receive() ([]genetlink.Message, []netlink.Message, error) {
	if f.recvErr != nil {
		return nil, nil, f.recvErr
	}
	for {
		select {
		case msgs := <-f.notes:
			return msgs, nil, nil
		case <-time.After(time.Millisecond):
		}
		f.mu.Lock()
		deadline := f.deadline
		f.mu.Unlock()
		if !deadline.IsZero() && time.Now().After(deadline) {
			return nil, nil, os.ErrDeadlineExceeded
		}
	}
}

func (f *fakeConn) JoinGroup(group uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.joined = append(f.joined, group)
	return f.joinErr
}

func (f *fakeConn) SetDeadline(t time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deadline = t
	return f.setErr
}

func (f *fakeConn) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakeConn) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

func ack(genetlink.Message) ([]genetlink.Message, error) { return nil, nil }

// testClient returns a client whose command socket is cmd and whose scan
// subscriptions open listener.
func testClient(cmd, listener *fakeConn) *Client {
	return &Client{conn: cmd, family: testFamily, dial: func() (genlConn, error) { return listener, nil }}
}

func TestDial(t *testing.T) {
	errOpen := errors.New("socket refused")
	errFamily := errors.New("family lookup failed")
	tests := []struct {
		name       string
		open       func() (genlConn, error)
		conn       *fakeConn
		wantErr    error
		wantClosed bool
	}{
		{name: "resolves the family", conn: &fakeConn{family: testFamily}},
		{name: "open fails", open: func() (genlConn, error) { return nil, errOpen }, wantErr: errOpen},
		{name: "unsupported platform", open: func() (genlConn, error) { return nil, ErrUnsupported }, wantErr: ErrUnsupported},
		{name: "no nl80211", conn: &fakeConn{familyErr: os.ErrNotExist}, wantErr: ErrNotAvailable, wantClosed: true},
		{name: "family lookup fails", conn: &fakeConn{familyErr: errFamily}, wantErr: errFamily, wantClosed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			open := tt.open
			if open == nil {
				open = func() (genlConn, error) { return tt.conn, nil }
			}
			c, err := dial(open)
			assertErr(t, err, tt.wantErr)
			if tt.wantErr == nil {
				if c.family.ID != testFamilyID {
					t.Errorf("family = %+v", c.family)
				}
				if err := c.Close(); err != nil || !tt.conn.isClosed() {
					t.Errorf("Close = %v, closed %v", err, tt.conn.isClosed())
				}
			}
			if tt.conn != nil && tt.conn.isClosed() != (tt.wantErr == nil || tt.wantClosed) {
				t.Errorf("socket closed = %v", tt.conn.isClosed())
			}
		})
	}
}

// TestDialGivesUp: the kernel's answer can be lost, and a caller may hold a
// radio it has to give back.
func TestDialGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn, begun := &fakeConn{silent: true}, time.Now()
		_, err := dial(func() (genlConn, error) { return conn, nil })
		assertErr(t, err, os.ErrDeadlineExceeded)
		if took := time.Since(begun); took != maxDialWait || !conn.isClosed() {
			t.Errorf("gave up after %v, socket closed %v", took, conn.isClosed())
		}
	})
}

// TestDialPlatform runs the real dial: off Linux it must say so, and on Linux
// it opens unless the kernel has no nl80211, as on most CI runners.
func TestDialPlatform(t *testing.T) {
	c, err := Dial()
	if err != nil {
		if !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrNotAvailable) {
			t.Fatalf("Dial: %v", err)
		}
		return
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestInterfaces(t *testing.T) {
	station := encode(t, func(ae *netlink.AttributeEncoder) {
		ae.Uint32(attrIfindex, testIfindex)
		ae.String(attrIfname, "wlan0")
		ae.Uint32(attrIftype, uint32(IfTypeStation))
	})
	p2p := encode(t, func(ae *netlink.AttributeEncoder) { ae.Uint32(attrIftype, 10) })
	errDump := errors.New("dump failed")
	tests := []struct {
		name    string
		reply   func(genetlink.Message) ([]genetlink.Message, error)
		want    []Interface
		wantErr error
	}{
		{
			name: "lists interfaces with an index",
			reply: func(genetlink.Message) ([]genetlink.Message, error) {
				return []genetlink.Message{{Data: station}, {Data: p2p}}, nil
			},
			want: []Interface{{Index: testIfindex, Name: "wlan0", Type: IfTypeStation}},
		},
		{
			name:    "dump fails",
			reply:   func(genetlink.Message) ([]genetlink.Message, error) { return nil, errDump },
			wantErr: errDump,
		},
		{
			name: "malformed reply",
			reply: func(genetlink.Message) ([]genetlink.Message, error) {
				return []genetlink.Message{{Data: []byte{1}}}, nil
			},
			wantErr: errAny,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &fakeConn{reply: tt.reply}
			got, err := testClient(cmd, nil).Interfaces(context.Background())
			assertErr(t, err, tt.wantErr)
			if len(got) != len(tt.want) || (len(got) == 1 && got[0] != tt.want[0]) {
				t.Errorf("Interfaces = %+v, want %+v", got, tt.want)
			}
			req := cmd.requests[0]
			if req.Header.Command != cmdGetInterface || req.Header.Version != testFamily.Version ||
				cmd.flags[0] != netlink.Request|netlink.Dump {
				t.Errorf("request = %+v, flags %v", req.Header, cmd.flags[0])
			}
		})
	}
}

func TestTriggerScan(t *testing.T) {
	ours := notification(t, cmdNewScanResults, testIfindex, 2412, 5180)
	tests := []struct {
		name    string
		reply   func(genetlink.Message) ([]genetlink.Message, error)
		notes   [][]genetlink.Message
		want    []uint32
		wantErr error
	}{
		{
			name:  "waits for this interface's results",
			reply: ack,
			notes: [][]genetlink.Message{
				{notification(t, cmdTriggerScan, testIfindex), notification(t, cmdNewScanResults, 9, 2437)},
				{ours},
			},
			want: []uint32{2412, 5180},
		},
		{
			name:    "another scan is running",
			reply:   func(genetlink.Message) ([]genetlink.Message, error) { return nil, syscall.EBUSY },
			notes:   [][]genetlink.Message{{ours}},
			want:    []uint32{2412, 5180},
			wantErr: ErrOtherScan,
		},
		{
			name:    "kernel aborts",
			reply:   ack,
			notes:   [][]genetlink.Message{{notification(t, cmdScanAborted, testIfindex)}},
			wantErr: ErrScanAborted,
		},
		{
			name:    "no CAP_NET_ADMIN",
			reply:   func(genetlink.Message) ([]genetlink.Message, error) { return nil, syscall.EPERM },
			wantErr: os.ErrPermission,
		},
		{
			name:  "malformed notification",
			reply: ack,
			notes: [][]genetlink.Message{{{
				Header: genetlink.Header{Command: cmdNewScanResults},
				Data:   []byte{3},
			}}},
			wantErr: errAny,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &fakeConn{reply: tt.reply}
			listener := &fakeConn{notes: make(chan []genetlink.Message, len(tt.notes))}
			for _, n := range tt.notes {
				listener.notes <- n
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			freqs, err := testClient(cmd, listener).TriggerScan(ctx, testIfindex)
			assertErr(t, err, tt.wantErr)
			if !slices.Equal(freqs, tt.want) {
				t.Errorf("channels = %v, want %v", freqs, tt.want)
			}
			if !listener.isClosed() || len(listener.joined) != 1 || listener.joined[0] != testGroupID {
				t.Errorf("listener closed %v, joined %v", listener.isClosed(), listener.joined)
			}
			assertTriggerRequest(t, cmd)
		})
	}
}

// assertTriggerRequest checks the scan request names the interface and asks
// for an active scan with the wildcard SSID.
func assertTriggerRequest(t *testing.T, cmd *fakeConn) {
	t.Helper()
	req := cmd.requests[0]
	if req.Header.Command != cmdTriggerScan || cmd.flags[0] != netlink.Request|netlink.Acknowledge {
		t.Fatalf("request = %+v, flags %v", req.Header, cmd.flags[0])
	}
	ad, err := netlink.NewAttributeDecoder(req.Data)
	if err != nil {
		t.Fatal(err)
	}
	var ifindex uint32
	var ssids [][]byte
	for ad.Next() {
		switch ad.Type() {
		case attrIfindex:
			ifindex = ad.Uint32()
		case attrScanSSIDs:
			ad.Nested(func(nad *netlink.AttributeDecoder) error {
				for nad.Next() {
					ssids = append(ssids, nad.Bytes())
				}
				return nil
			})
		}
	}
	if err := ad.Err(); err != nil || ifindex != testIfindex || len(ssids) != 1 || len(ssids[0]) != 0 {
		t.Errorf("request attributes: ifindex %d, SSIDs %q, err %v", ifindex, ssids, err)
	}
}

func TestTriggerScanSubscription(t *testing.T) {
	errDial := errors.New("dial failed")
	errJoin := errors.New("join failed")
	errDeadline := errors.New("deadline unsupported")

	t.Run("no scan group", func(t *testing.T) {
		c := testClient(&fakeConn{reply: ack}, &fakeConn{})
		c.family.Groups = nil
		_, err := c.TriggerScan(context.Background(), testIfindex)
		assertErr(t, err, errAny)
	})
	t.Run("subscription socket fails", func(t *testing.T) {
		c := testClient(&fakeConn{reply: ack}, nil)
		c.dial = func() (genlConn, error) { return nil, errDial }
		_, err := c.TriggerScan(context.Background(), testIfindex)
		assertErr(t, err, errDial)
	})
	t.Run("join fails", func(t *testing.T) {
		listener := &fakeConn{joinErr: errJoin}
		_, err := testClient(&fakeConn{reply: ack}, listener).TriggerScan(context.Background(), testIfindex)
		assertErr(t, err, errJoin)
		if !listener.isClosed() {
			t.Error("listener left open")
		}
	})
	t.Run("command deadline fails", func(t *testing.T) {
		c := testClient(&fakeConn{reply: ack, setErr: errDeadline}, &fakeConn{})
		_, err := c.TriggerScan(context.Background(), testIfindex)
		assertErr(t, err, errDeadline)
	})
	t.Run("listener deadline fails", func(t *testing.T) {
		c := testClient(&fakeConn{reply: ack}, &fakeConn{setErr: errDeadline})
		_, err := c.TriggerScan(context.Background(), testIfindex)
		assertErr(t, err, errDeadline)
	})
}

func TestTriggerScanWait(t *testing.T) {
	errRecv := errors.New("socket closed")
	t.Run("socket deadline passes", func(t *testing.T) {
		listener := &fakeConn{recvErr: os.ErrDeadlineExceeded}
		_, err := testClient(&fakeConn{reply: ack}, listener).TriggerScan(context.Background(), testIfindex)
		assertErr(t, err, os.ErrDeadlineExceeded)
	})
	t.Run("receive fails", func(t *testing.T) {
		listener := &fakeConn{recvErr: errRecv}
		_, err := testClient(&fakeConn{reply: ack}, listener).TriggerScan(context.Background(), testIfindex)
		assertErr(t, err, errRecv)
	})
	t.Run("context deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		listener := &fakeConn{}
		_, err := testClient(&fakeConn{reply: ack}, listener).TriggerScan(ctx, testIfindex)
		if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("error = %v, want a deadline", err)
		}
	})
	t.Run("cancelled while waiting", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(20*time.Millisecond, cancel)
		_, err := testClient(&fakeConn{reply: ack}, &fakeConn{}).TriggerScan(ctx, testIfindex)
		assertErr(t, err, context.Canceled)
	})
	t.Run("cancelled before the trigger", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		cmd := &fakeConn{reply: func(genetlink.Message) ([]genetlink.Message, error) { return nil, os.ErrDeadlineExceeded }}
		_, err := testClient(cmd, &fakeConn{}).TriggerScan(ctx, testIfindex)
		assertErr(t, err, context.Canceled)
	})
}

func TestScanResults(t *testing.T) {
	entry := bssMessage(t, func(ae *netlink.AttributeEncoder) {
		ae.Bytes(bssBSSID, testBSSID)
		ae.Int32(bssSignalMBM, -4200)
	})
	errDump := errors.New("dump failed")
	tests := []struct {
		name    string
		reply   func(genetlink.Message) ([]genetlink.Message, error)
		want    int
		wantErr error
	}{
		{
			name:  "decodes the table",
			reply: func(genetlink.Message) ([]genetlink.Message, error) { return []genetlink.Message{entry}, nil },
			want:  1,
		},
		{
			name:    "dump fails",
			reply:   func(genetlink.Message) ([]genetlink.Message, error) { return nil, errDump },
			wantErr: errDump,
		},
		{
			name: "malformed table",
			reply: func(genetlink.Message) ([]genetlink.Message, error) {
				return []genetlink.Message{{Data: []byte{5}}}, nil
			},
			wantErr: errAny,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &fakeConn{reply: tt.reply}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			got, err := testClient(cmd, nil).ScanResults(ctx, testIfindex)
			assertErr(t, err, tt.wantErr)
			if len(got) != tt.want {
				t.Errorf("ScanResults = %+v, want %d entries", got, tt.want)
			}
			if req := cmd.requests[0]; req.Header.Command != cmdGetScan || cmd.flags[0] != netlink.Request|netlink.Dump {
				t.Errorf("request = %+v, flags %v", req.Header, cmd.flags[0])
			}
		})
	}
}

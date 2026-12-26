// SPDX-License-Identifier: BUSL-1.1

package nl80211

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	"github.com/mdlayher/genetlink"
	"github.com/mdlayher/netlink"
)

// maxScanWait bounds [Client.TriggerScan] when the caller's context has no
// earlier deadline. A multi-band scan with DFS channels takes several
// seconds; past this the radio is not coming back, and saying so beats
// blocking forever.
const maxScanWait = 30 * time.Second

// maxDialWait bounds [Dial]. The kernel answers from memory, so a lookup that
// takes longer has lost its answer.
const maxDialWait = 10 * time.Second

// genlConn is the part of *genetlink.Conn the client uses, so tests can stand
// in for the kernel.
type genlConn interface {
	GetFamily(name string) (genetlink.Family, error)
	Execute(m genetlink.Message, family uint16, flags netlink.HeaderFlags) ([]genetlink.Message, error)
	Receive() ([]genetlink.Message, []netlink.Message, error)
	JoinGroup(group uint32) error
	SetDeadline(t time.Time) error
	Close() error
}

// Client is a connection to the kernel's nl80211 family. It is not safe for
// concurrent use; open one per goroutine.
type Client struct {
	conn   genlConn
	family genetlink.Family
	dial   func() (genlConn, error)
}

// Dial opens generic netlink and resolves the nl80211 family. It returns
// [ErrNotAvailable] when the kernel has no nl80211, and [ErrUnsupported]
// on a platform other than Linux. It gives up after 10 seconds without an
// answer; the error then satisfies errors.Is(err, os.ErrDeadlineExceeded).
func Dial() (*Client, error) {
	return dial(dialGenl)
}

func dial(open func() (genlConn, error)) (*Client, error) {
	conn, err := open()
	if errors.Is(err, ErrUnsupported) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("nl80211: open generic netlink: %w", err)
	}
	family, err := lookUp(conn)
	if err != nil {
		_ = conn.Close()
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotAvailable
		}
		return nil, fmt.Errorf("nl80211: resolve family: %w", err)
	}
	return &Client{conn: conn, family: family, dial: open}, nil
}

// lookUp resolves the family within maxDialWait. Each later request sets a
// deadline of its own.
func lookUp(conn genlConn) (genetlink.Family, error) {
	if err := conn.SetDeadline(time.Now().Add(maxDialWait)); err != nil {
		return genetlink.Family{}, err
	}
	return conn.GetFamily(familyName)
}

// Close closes the connection.
func (c *Client) Close() error {
	return c.conn.Close()
}

// Interfaces lists the wireless interfaces in the order the kernel reports
// them.
func (c *Client) Interfaces(ctx context.Context) ([]Interface, error) {
	msgs, err := c.execute(ctx, cmdGetInterface, nil, netlink.Dump)
	if err != nil {
		return nil, fmt.Errorf("nl80211: list interfaces: %w", err)
	}
	found := make([]Interface, 0, len(msgs))
	for _, m := range msgs {
		ifi, ok, err := parseInterface(m.Data)
		if err != nil {
			return nil, fmt.Errorf("nl80211: decode interface: %w", err)
		}
		if ok {
			found = append(found, ifi)
		}
	}
	return found, nil
}

// TriggerScan starts an active scan on interface ifindex, probing with the
// wildcard SSID, and waits for the kernel to report it finished. It returns the
// channels the scan covered, in MHz, or none if the kernel does not say: an access
// point on any other channel can be there without an entry in [Client.ScanResults],
// or with one from an earlier scan. It returns [ErrScanAborted] if the kernel
// abandoned the scan.
//
// Triggering needs CAP_NET_ADMIN; without it the error satisfies
// errors.Is(err, os.ErrPermission). Reading the kernel's last results with
// [Client.ScanResults] does not, so whether to fall back to them is the
// caller's choice. If another program's scan is already running, TriggerScan waits
// for that one and returns its channels with [ErrOtherScan].
//
// The wait ends at the context's deadline, or after 30 seconds if that comes
// first.
func (c *Client) TriggerScan(ctx context.Context, ifindex uint32) ([]uint32, error) {
	// Subscribed before triggering, so a scan over cached channels cannot
	// finish before anyone is listening. On its own socket: notifications
	// carry sequence number 0, and joined to the command socket they would
	// interleave with the trigger's acknowledgement and fail it as a
	// mismatched reply.
	listener, err := c.subscribe()
	if err != nil {
		return nil, err
	}
	defer func() { _ = listener.Close() }()

	ae := netlink.NewAttributeEncoder()
	ae.Uint32(attrIfindex, ifindex)
	// One zero-length SSID is the wildcard probe request that makes the scan
	// active. Without it the scan is passive and sees fewer networks.
	ae.Nested(attrScanSSIDs, func(nae *netlink.AttributeEncoder) error {
		nae.Bytes(1, nil)
		return nil
	})
	attrs, err := ae.Encode()
	if err != nil {
		return nil, fmt.Errorf("nl80211: encode scan request: %w", err)
	}

	_, err = c.execute(ctx, cmdTriggerScan, attrs, netlink.Acknowledge)
	other := errors.Is(err, syscall.EBUSY)
	if err != nil && !other {
		return nil, fmt.Errorf("nl80211: trigger scan on interface %d: %w", ifindex, err)
	}
	freqs, err := waitForScan(ctx, listener, ifindex)
	if err == nil && other {
		err = ErrOtherScan
	}
	return freqs, err
}

// ScanResults dumps the kernel's BSS table for interface ifindex.
func (c *Client) ScanResults(ctx context.Context, ifindex uint32) ([]BSS, error) {
	ae := netlink.NewAttributeEncoder()
	ae.Uint32(attrIfindex, ifindex)
	attrs, err := ae.Encode()
	if err != nil {
		return nil, fmt.Errorf("nl80211: encode scan dump: %w", err)
	}
	msgs, err := c.execute(ctx, cmdGetScan, attrs, netlink.Dump)
	if err != nil {
		return nil, fmt.Errorf("nl80211: read scan results on interface %d: %w", ifindex, err)
	}
	found, err := parseScan(msgs)
	if err != nil {
		return nil, fmt.Errorf("nl80211: decode scan results on interface %d: %w", ifindex, err)
	}
	return found, nil
}

// execute sends one request on the command socket within ctx.
func (c *Client) execute(ctx context.Context, cmd uint8, attrs []byte, flags netlink.HeaderFlags) ([]genetlink.Message, error) {
	deadline, _ := ctx.Deadline()
	stop, err := bind(ctx, c.conn, deadline)
	if err != nil {
		return nil, err
	}
	defer stop()

	msgs, err := c.conn.Execute(
		genetlink.Message{
			Header: genetlink.Header{Command: cmd, Version: c.family.Version},
			Data:   attrs,
		},
		c.family.ID,
		netlink.Request|flags,
	)
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return msgs, err
}

// subscribe opens a second socket joined to the scan multicast group.
func (c *Client) subscribe() (genlConn, error) {
	var group uint32
	for _, g := range c.family.Groups {
		if g.Name == groupScan {
			group = g.ID
		}
	}
	if group == 0 {
		return nil, errors.New("nl80211: family has no scan multicast group")
	}

	listener, err := c.dial()
	if err != nil {
		return nil, fmt.Errorf("nl80211: open scan subscription: %w", err)
	}
	if err := listener.JoinGroup(group); err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("nl80211: subscribe to scan results: %w", err)
	}
	return listener, nil
}

// waitForScan reads the scan group until interface ifindex's scan finishes
// or aborts, and returns the channels it covered.
func waitForScan(ctx context.Context, listener genlConn, ifindex uint32) ([]uint32, error) {
	deadline := time.Now().Add(maxScanWait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	stop, err := bind(ctx, listener, deadline)
	if err != nil {
		return nil, err
	}
	defer stop()

	for {
		msgs, _, err := listener.Receive()
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if errors.Is(err, os.ErrDeadlineExceeded) {
				return nil, fmt.Errorf("nl80211: scan on interface %d did not finish in time: %w", ifindex, err)
			}
			return nil, fmt.Errorf("nl80211: await scan results: %w", err)
		}
		for _, m := range msgs {
			if freqs, done, err := scanDone(m, ifindex); done || err != nil {
				return freqs, err
			}
		}
	}
}

// bind sets conn's deadline and, until the returned stop is called, expires
// it when ctx is cancelled, so a blocked read returns. stop waits for an
// expiry already under way, so it cannot land on the next call's deadline.
func bind(ctx context.Context, conn genlConn, deadline time.Time) (func(), error) {
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, fmt.Errorf("nl80211: set deadline: %w", err)
	}
	expired := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(expired)
		_ = conn.SetDeadline(time.Unix(1, 0))
	})
	return func() {
		if !stop() {
			<-expired
		}
	}, nil
}

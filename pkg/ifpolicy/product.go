// SPDX-License-Identifier: BUSL-1.1

package ifpolicy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"runtime"
	"strconv"
)

// ErrNeedsOperator means a daemon cannot record an approval: it does not own
// the policy file and no root helper answered. The product shows the command
// the operator runs instead.
var ErrNeedsOperator = errors.New("this daemon cannot record interface approvals")

// RefusedError is the root helper's refusal of one request.
type RefusedError struct {
	Reply Reply
}

func (e *RefusedError) Error() string {
	return fmt.Sprintf("interface approval helper refused (%s): %s", e.Reply.Verdict, e.Reply.Message)
}

// Product is what a product decides about its policy file: the grammar, where
// the installed file is, and the Linux package's root helper. Everything else
// is this package's mechanism.
type Product[E any] struct {
	// Codec is the grammar of one entry.
	Codec Codec[E]
	// Path is the installed, root-owned policy file (SYSTEM and
	// Administrators on Windows).
	Path string
	// SocketPath is where the Linux package's root helper listens; empty
	// when the product has none.
	SocketPath string
	// ServiceAccount is the Linux package's service account, the only peer
	// the root helper serves.
	ServiceAccount string
}

// Store is where a daemon reads its policy file and records a change.
type Store[E any] struct {
	// File is the policy file and the trust it is read with.
	File File[E]
	// send edits through the root helper, for a daemon that cannot write
	// File; nil when there is no helper.
	send func(context.Context, Request[E]) (Reply, error)
}

// Installed is the installed daemon's store: the operator-owned file at
// p.Path and, on Linux, the root helper behind p.SocketPath.
func (p Product[E]) Installed() Store[E] {
	s := Store[E]{File: File[E]{Path: p.Path, Trust: OperatorTrust(), Codec: p.Codec}}
	if runtime.GOOS == "linux" && p.SocketPath != "" {
		s.send = func(ctx context.Context, request Request[E]) (Reply, error) {
			return Send(ctx, p.SocketPath, p.Codec, request)
		}
	}
	return s
}

// Own is a file this process owns, for a daemon run by hand with a policy
// file on its command line, the browser suites and tests: whoever writes the
// daemon's command line already decides what it may do.
func (p Product[E]) Own(path string) Store[E] {
	return Store[E]{File: File[E]{Path: path, Trust: ProcessTrust(), Codec: p.Codec}}
}

// Path is the policy file.
func (s Store[E]) Path() string { return s.File.Path }

// Load reads the entries. A file that does not exist approves nothing.
func (s Store[E]) Load() ([]E, error) { return s.File.Load() }

// Writable reports whether this process may edit the file itself: root (or
// the Windows administrator) for the installed file.
func (s Store[E]) Writable() bool { return CanWrite(s.File.Trust) }

// Approve records entry: directly when this process may write the file,
// otherwise through the root helper. ErrNeedsOperator means neither is
// possible; a *RefusedError is the helper's refusal.
func (s Store[E]) Approve(ctx context.Context, entry E) (Outcome, error) {
	if s.Writable() {
		return s.File.Add(entry)
	}
	reply, err := s.Send(ctx, Request[E]{Verb: VerbAdd, Entry: entry})
	if err != nil {
		return "", err
	}
	return Outcome(reply.Verdict), nil
}

// Remove withdraws entry; it wraps ErrAbsent when entry was not approved.
// Only a process that may write the file removes.
func (s Store[E]) Remove(entry E) (Outcome, error) { return s.File.Remove(entry) }

// Send asks the root helper to apply request, for a daemon that cannot write
// the file. ErrNeedsOperator means there is no helper or it did not answer; a
// *RefusedError is a reply that applied nothing.
func (s Store[E]) Send(ctx context.Context, request Request[E]) (Reply, error) {
	if s.send == nil {
		return Reply{}, ErrNeedsOperator
	}
	reply, err := s.send(ctx, request)
	if errors.Is(err, ErrUnavailable) {
		return Reply{}, fmt.Errorf("%w: %w", ErrNeedsOperator, err)
	}
	if err != nil {
		return Reply{}, err
	}
	if !reply.Done() {
		return reply, &RefusedError{Reply: reply}
	}
	return reply, nil
}

// ServeHelper is the root helper's side for one connection: systemd passes
// the accepted socket as stdin (and stdout), it serves the one request
// against the installed file for p.ServiceAccount, and closes every
// descriptor on the connection, since the daemon sees the reply end only once
// all of them are. A request it refuses is answered and returned, not an
// error, so a bad request leaves no failed unit; the product logs the result.
// It is an error only when stdin is not a socket connection.
func (p Product[E]) ServeHelper(stdin, stdout *os.File) (Peer, string, Reply, error) {
	conn, err := net.FileConn(stdin)
	if err != nil {
		return Peer{}, "", Reply{}, fmt.Errorf("stdin is not the socket connection systemd passes: %w", err)
	}
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		_ = conn.Close()
		return Peer{}, "", Reply{}, errors.New("stdin is not a unix socket connection")
	}
	var peer Peer
	var request string
	var reply Reply
	if recorder, setupErr := p.recorder(); setupErr != nil {
		reply = Answer(unixConn, Reply{Verdict: VerdictFailed, Message: setupErr.Error()})
	} else {
		peer, request, reply = recorder.Serve(unixConn)
	}
	_ = unixConn.Close()
	_ = stdin.Close()
	_ = stdout.Close()
	return peer, request, reply, nil
}

// recorder is the installed helper's recorder: the root-owned file, root
// trust, and the service account as the only peer.
func (p Product[E]) recorder() (Recorder[E], error) {
	if os.Geteuid() != 0 {
		return Recorder[E]{}, errors.New("the approval helper writes the root-owned policy file and must run as root")
	}
	account, err := user.Lookup(p.ServiceAccount)
	if err != nil {
		return Recorder[E]{}, fmt.Errorf("look up the %s service account: %w", p.ServiceAccount, err)
	}
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil {
		return Recorder[E]{}, fmt.Errorf("uid %q of the %s account: %w", account.Uid, p.ServiceAccount, err)
	}
	return Recorder[E]{
		File:       File[E]{Path: p.Path, Trust: OperatorTrust(), Codec: p.Codec},
		AllowedUID: uint32(uid),
		Interfaces: HostInterfaces,
	}, nil
}

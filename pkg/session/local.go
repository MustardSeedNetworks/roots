// SPDX-License-Identifier: BUSL-1.1

package session

import "time"

const (
	// LocalTTL is the life of a local credential. The daemon republishes at
	// half of it, so a command line never reads one about to expire, and a
	// copy taken off the host is worthless within a day.
	LocalTTL = 24 * time.Hour

	// maxLocal keeps, per account, the credential just published and the one
	// before it, so a command still running on the old one is not cut off by a
	// republish.
	maxLocal = 2

	// maxLocalTotal bounds local credentials across accounts.
	maxLocalTotal = 256
)

// Local is the credential a daemon publishes, owner-only, for its own command
// line. It has no refresh token and is never a cookie: the daemon issues a new
// one with [Manager.IssueLocal] rather than refreshing it.
type Local struct {
	Token   string
	Expires time.Time
}

// IssueLocal opens a [KindLocal] session for username and returns its bearer.
// It is verified by [Manager.Authenticate] like any access token, ends with
// the account epoch, with [Manager.RevokeAccount] and [Manager.RevokeAll], and
// lasts [LocalTTL]. A third issue for one account ends that account's oldest
// of the two kept.
func (m *Manager) IssueLocal(username string) (Local, error) {
	epoch, err := m.epochToStart(username)
	if err != nil {
		return Local{}, err
	}
	id, err := randomText(idBytes)
	if err != nil {
		return Local{}, err
	}
	jti, err := randomText(idBytes)
	if err != nil {
		return Local{}, err
	}
	now := m.now()
	s := &session{id: id, kind: KindLocal, username: username, epoch: epoch, created: now, expires: now.Add(LocalTTL), ended: make(chan struct{})}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepLocked(now)
	token, err := m.signLocked(s, jti, now, s.expires)
	if err != nil {
		return Local{}, err
	}
	m.makeRoomLocked(KindLocal, username, maxLocal, maxLocalTotal)
	m.sessions[id] = s
	return Local{Token: token, Expires: s.expires}, nil
}

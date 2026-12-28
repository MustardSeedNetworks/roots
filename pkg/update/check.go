// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/callout"
	"github.com/MustardSeedNetworks/roots/pkg/release"
)

// ErrCheckOff reports a check asked for while the product may not call out:
// first-run setup is not complete, or the operator has not turned checking
// on. No connection was attempted.
var ErrCheckOff = errors.New("update checking is off")

// DefaultCheckInterval is how often the daemon looks for a release while
// checking is on.
const DefaultCheckInterval = 6 * time.Hour

// checkTimeout bounds one lookup, so a dead source cannot pile up checks.
const checkTimeout = 30 * time.Second

// Availability is what the last check found, for the UI's notice.
type Availability struct {
	CheckedAt time.Time `json:"checkedAt"`
	Running   string    `json:"running"`
	Latest    string    `json:"latest,omitempty"`
	Available bool      `json:"available"`
	// NotesURL is the release's notes page; empty for a mirror or directory.
	NotesURL string `json:"notesUrl,omitempty"`
	// Error is why the last check failed, when it did.
	Error string `json:"error,omitempty"`
	// Texts and Detail are Error by code, as in a [Status].
	Texts  []apierr.Text `json:"texts,omitempty"`
	Detail string        `json:"detail,omitempty"`
}

// Checker is the daemon's half: it looks up the newest release once setup is
// complete and the operator has turned checking on, and never otherwise. It
// only reads the source's latest tag. Installing is the privileged verb's job,
// after it verifies the release. Build it with [NewChecker].
type Checker struct {
	product Product
	dataDir string
	running string
	gate    callout.Gate

	// NewSource resolves the saved source; release.ParseSource when nil.
	NewSource func(spec, repository string, client *http.Client) (release.Source, error)
	// Transport is the base the callout gate wraps; nil honours the proxy
	// environment.
	Transport *http.Transport
	Interval  time.Duration
	Log       *slog.Logger
	// Now is the clock; time.Now when nil.
	Now func() time.Time

	mu   sync.Mutex
	last Availability
	have bool
}

// NewChecker returns the checker for product, whose data directory is dataDir
// and whose running version is running (with or without the leading v).
// setupComplete reports whether first-run setup has claimed the install; it
// is required, and until it reports true the checker attempts no connection.
func NewChecker(product Product, dataDir, running string, setupComplete func() (bool, error)) (*Checker, error) {
	gate, err := CalloutGate(dataDir, setupComplete)
	if err != nil {
		return nil, err
	}
	return &Checker{product: product, dataDir: dataDir, running: running, gate: gate}, nil
}

// Last returns the most recent check, and false before the first one.
func (c *Checker) Last() (Availability, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last, c.have
}

// Check looks up the newest release now. It returns ErrCheckOff, having
// attempted no connection, unless the callout gate is open.
func (c *Checker) Check(ctx context.Context) (Availability, error) {
	settings, err := LoadSettings(c.dataDir)
	if err != nil {
		return Availability{}, err
	}
	if err = c.gate.Open(); err != nil {
		return c.checkOff(err)
	}
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	running := strings.TrimPrefix(c.running, "v")
	avail := Availability{CheckedAt: now().UTC(), Running: running}
	latest, err := c.latest(ctx, settings.SourceSpec())
	if err != nil {
		if off := c.gate.Open(); off != nil { // since this check began
			return c.checkOff(off)
		}
		// A caller that went away says nothing about the source. One whose time ran out does: it is too slow.
		if errors.Is(ctx.Err(), context.Canceled) {
			return Availability{}, fmt.Errorf("find the latest release: %w", context.Canceled)
		}
		avail.Error = err.Error()
		avail.Texts, avail.Detail = textsFor(notFetched(fmt.Errorf("find the latest release: %w", err)))
		c.log().WarnContext(ctx, "update check failed", "event", "update.check_failed", "error", err)
	} else {
		avail.Latest = strings.TrimPrefix(latest, "v")
		avail.Available = Newer(avail.Latest, running)
		if avail.Available {
			avail.NotesURL = c.product.ReleaseNotesURL(settings.SourceSpec(), avail.Latest)
		}
		c.log().InfoContext(ctx, "update check",
			"event", "update.checked", "running", running, "latest", avail.Latest, "available", avail.Available)
	}
	c.mu.Lock()
	c.last, c.have = avail, true
	c.mu.Unlock()
	if err != nil {
		return avail, fmt.Errorf("find the latest release: %w", err)
	}
	return avail, nil
}

func (c *Checker) latest(ctx context.Context, spec string) (string, error) {
	var latest string
	err := c.withSource(ctx, spec, func(ctx context.Context, src release.Source) (err error) {
		latest, err = src.Latest(ctx)
		return err
	})
	return latest, err
}

// checkOff forgets the last result, which a product that may not call out does not offer.
func (c *Checker) checkOff(reason error) (Availability, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last, c.have = Availability{}, false
	return Availability{}, fmt.Errorf("%w: %w", ErrCheckOff, reason)
}

// Changelog returns the release notes of every release newer than the running
// one and no newer than target, newest first, from the saved source. Like
// [Checker.Check] it returns ErrCheckOff, having attempted no connection,
// unless the callout gate is open. A target that is not newer returns
// ErrNotNewer, and a source that publishes no notes (a mirror or a directory)
// returns release.ErrNoNotes; the UI then links [Availability.NotesURL] or
// shows none. The notes are the source's unsigned text: render them as text.
func (c *Checker) Changelog(ctx context.Context, target string) ([]release.Notes, error) {
	settings, err := LoadSettings(c.dataDir)
	if err != nil {
		return nil, err
	}
	if err = c.gate.Open(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCheckOff, err)
	}
	from, to := "v"+strings.TrimPrefix(c.running, "v"), "v"+strings.TrimPrefix(target, "v")
	if !Newer(to, from) {
		return nil, fmt.Errorf("%w: %s is not newer than %s", ErrNotNewer, to, from)
	}
	var notes []release.Notes
	err = c.withSource(ctx, settings.SourceSpec(), func(ctx context.Context, src release.Source) (err error) {
		notes, err = release.NotesBetween(ctx, src, from, to)
		return err
	})
	return notes, err
}

// withSource runs use against the saved source, over a client whose every
// request and connection passes the callout gate, within checkTimeout.
func (c *Checker) withSource(ctx context.Context, spec string, use func(context.Context, release.Source) error) error {
	parse := release.ParseSource
	if c.NewSource != nil {
		parse = c.NewSource
	}
	tr := c.gate.Transport(c.Transport)
	defer tr.CloseIdleConnections()
	client := &http.Client{Timeout: checkTimeout, Transport: tr}
	src, err := parse(spec, c.product.Repository, client)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	return use(ctx, src)
}

// Run checks at once and then every Interval until ctx ends. Each round
// re-reads the settings, so turning checking off stops the requests without a
// restart.
func (c *Checker) Run(ctx context.Context) {
	interval := c.Interval
	if interval <= 0 {
		interval = DefaultCheckInterval
	}
	defer time.AfterFunc(settleGrace+time.Minute, c.warnCutShort).Stop()
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		_, _ = c.Check(ctx) // a failed round is logged in Check and waits for the next
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// warnCutShort says in the daemon's log what the status file says to the UI.
func (c *Checker) warnCutShort() {
	st, found, err := LoadStatus(c.dataDir)
	if err != nil || !found || !st.CutShort(time.Now()) {
		return
	}
	c.log().Warn(fmt.Sprintf("the update to %s was cut short and is not finished; %s to finish it",
		st.To, c.product.runUpdate()), "event", "update.unsettled", "from", st.From, "to", st.To, "since", st.At)
}

func (c *Checker) log() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.Default()
}

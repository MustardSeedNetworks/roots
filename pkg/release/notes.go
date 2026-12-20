// SPDX-License-Identifier: BUSL-1.1

package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/mod/semver"
)

// Release notes are not signed: they are the source's own text, shown to an
// administrator next to the Install button and never acted on. Each body is
// capped and must be rendered as text, never as HTML.
const (
	notesPerPage = 100
	// maxNotesPages bounds one changelog to 1,000 published releases.
	maxNotesPages = 10
	// maxNotesPageBytes bounds one page of the GitHub release list, bodies
	// included.
	maxNotesPageBytes = 16 << 20
	// MaxNotesBytes is the most of one release's notes a changelog returns.
	MaxNotesBytes = 64 << 10
)

// ErrNoNotes reports a source that publishes no release notes: a mirror or a
// directory. Only GitHub releases carry them.
var ErrNoNotes = errors.New("release: this source publishes no release notes")

// Notes is one release's notes as the source publishes them.
type Notes struct {
	Tag         string    `json:"tag"`
	Body        string    `json:"body"`
	PublishedAt time.Time `json:"publishedAt,omitzero"`
	// Truncated reports a body cut to MaxNotesBytes.
	Truncated bool `json:"truncated,omitempty"`
}

// Changelog is a Source that publishes release notes.
type Changelog interface {
	// NotesBetween returns the notes of every published release newer than
	// from and no newer than to, newest first.
	NotesBetween(ctx context.Context, from, to string) ([]Notes, error)
}

// NotesBetween returns the notes of every release src publishes that is newer
// than from and no newer than to (both vMAJOR.MINOR.PATCH), newest first. A
// source without notes returns ErrNoNotes, having made no request.
func NotesBetween(ctx context.Context, src Source, from, to string) ([]Notes, error) {
	if err := checkTag(from); err != nil {
		return nil, err
	}
	if err := checkTag(to); err != nil {
		return nil, err
	}
	c, ok := src.(Changelog)
	if !ok {
		return nil, ErrNoNotes
	}
	return c.NotesBetween(ctx, from, to)
}

// NotesBetween lists the GitHub releases, newest first, until it passes from.
// Drafts, pre-releases and tags that are not vMAJOR.MINOR.PATCH are skipped.
func (s *httpSource) NotesBetween(ctx context.Context, from, to string) ([]Notes, error) {
	if !s.githubAPI {
		return nil, ErrNoNotes
	}
	var notes []Notes
	for page := 1; page <= maxNotesPages; page++ {
		releases, err := s.notesPage(ctx, page)
		if err != nil {
			return nil, err
		}
		passed := false
		for _, r := range releases {
			if r.Draft || r.Prerelease || !tagPattern.MatchString(r.TagName) {
				continue
			}
			switch {
			case semver.Compare(r.TagName, from) <= 0:
				passed = true
			case semver.Compare(r.TagName, to) <= 0:
				notes = append(notes, r.notes())
			}
		}
		if passed || len(releases) < notesPerPage {
			break
		}
	}
	slices.SortFunc(notes, func(a, b Notes) int { return semver.Compare(b.Tag, a.Tag) })
	return slices.CompactFunc(notes, func(a, b Notes) bool { return a.Tag == b.Tag }), nil
}

type githubRelease struct {
	TagName     string    `json:"tag_name"`
	Body        string    `json:"body"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
}

func (r githubRelease) notes() Notes {
	n := Notes{Tag: r.TagName, Body: r.Body, PublishedAt: r.PublishedAt.UTC()}
	if len(n.Body) > MaxNotesBytes {
		cut := MaxNotesBytes
		for cut > 0 && !utf8.RuneStart(n.Body[cut]) {
			cut--
		}
		n.Body, n.Truncated = n.Body[:cut], true
	}
	n.Body = strings.ToValidUTF8(n.Body, "\uFFFD")
	return n
}

func (s *httpSource) notesPage(ctx context.Context, page int) ([]githubRelease, error) {
	url := strings.TrimSuffix(s.latestURL, "/latest") + "?per_page=" + strconv.Itoa(notesPerPage) +
		"&page=" + strconv.Itoa(page)
	body, err := s.get(ctx, url)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, maxNotesPageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("release: read %s: %w", url, err)
	}
	if len(data) > maxNotesPageBytes {
		return nil, fmt.Errorf("release: %s is larger than %d bytes", url, maxNotesPageBytes)
	}
	var releases []githubRelease
	if err = json.Unmarshal(data, &releases); err != nil {
		return nil, fmt.Errorf("release: decode %s: %w", url, err)
	}
	return releases, nil
}

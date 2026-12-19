// SPDX-License-Identifier: BUSL-1.1

package passwordpolicy

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/callout"
)

// HIBPEndpoint is the public Pwned Passwords range API.
const HIBPEndpoint = "https://api.pwnedpasswords.com/range/"

const (
	// hibpTimeout bounds one lookup: a slow network must not stall a password
	// change while DNS times out.
	hibpTimeout = 5 * time.Second
	// hibpMaxBody caps the response. A real range answer is tens of KiB even
	// padded; anything larger is not the API.
	hibpMaxBody = 2 << 20
	// hibpPrefixLen is how much of the SHA-1 hex digest leaves the host.
	hibpPrefixLen = 5
)

// ErrBreachUnavailable wraps every reason a lookup could not answer: no
// network, a timeout, a non-2xx status, an unreadable body. [Check] records it
// as "not checked" and never rejects on it, so an unreachable third party
// cannot stop an operator setting a password.
var ErrBreachUnavailable = errors.New("passwordpolicy: breach lookup unavailable")

// HIBP is a [BreachChecker] over the Have I Been Pwned k-anonymity range API.
// Only the first five hex characters of the password's SHA-1 leave the host,
// and the request asks for a padded answer so its size does not hint at the
// prefix either. SHA-1 is the API's fixed contract, not a security choice:
// the digest is never stored or compared for authentication.
//
// It makes a network request, so a product constructs one only when the
// operator has opted in; the opt-in (an environment variable, a setting) is
// the product's. Every request also passes a callout gate that stays closed
// until first-run setup is complete: the first administrator password gets
// the local checks only, and its lookup reports [ErrBreachUnavailable]
// wrapping callout.ErrSetupPending, with no connection attempted.
type HIBP struct {
	// Endpoint is the range URL the hash prefix is appended to.
	Endpoint string
	// UserAgent identifies the product, which the API's terms require.
	UserAgent string

	client *http.Client
}

// NewHIBP returns a checker for the public endpoint whose requests pass the
// callout gate: setupComplete, required, reports whether first-run setup has
// claimed the install.
func NewHIBP(userAgent string, setupComplete func() (bool, error)) (HIBP, error) {
	gate, err := callout.New(setupComplete, func() (bool, error) { return true, nil })
	if err != nil {
		return HIBP{}, err
	}
	return HIBP{
		Endpoint:  HIBPEndpoint,
		UserAgent: userAgent,
		client:    &http.Client{Timeout: hibpTimeout, Transport: gate.Transport(nil)},
	}, nil
}

// Count returns how many times the corpus has seen candidate, or an error
// wrapping [ErrBreachUnavailable] when the API did not answer.
func (h HIBP) Count(ctx context.Context, candidate string) (int, error) {
	sum := sha1.Sum([]byte(candidate))
	digest := strings.ToUpper(hex.EncodeToString(sum[:]))
	prefix, suffix := digest[:hibpPrefixLen], digest[hibpPrefixLen:]

	ctx, cancel := context.WithTimeout(ctx, hibpTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.Endpoint+prefix, nil)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrBreachUnavailable, err)
	}
	req.Header.Set("User-Agent", h.UserAgent)
	req.Header.Set("Add-Padding", "true")

	if h.client == nil {
		return 0, fmt.Errorf("%w: %w", ErrBreachUnavailable, callout.ErrNoPredicate)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrBreachUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return 0, fmt.Errorf("%w: status %d", ErrBreachUnavailable, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, hibpMaxBody+1))
	if err != nil {
		return 0, fmt.Errorf("%w: reading the answer: %w", ErrBreachUnavailable, err)
	}
	if len(body) > hibpMaxBody {
		return 0, fmt.Errorf("%w: answer larger than %d bytes", ErrBreachUnavailable, hibpMaxBody)
	}
	count, err := rangeCount(string(body), suffix)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrBreachUnavailable, err)
	}
	return count, nil
}

// rangeCount finds suffix among the "SUFFIX:COUNT" lines of a range answer.
// Padding lines carry a count of 0, so they never match a real hit.
func rangeCount(body, suffix string) (int, error) {
	for line := range strings.Lines(body) {
		got, countText, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok || !strings.EqualFold(got, suffix) {
			continue
		}
		count, err := strconv.Atoi(strings.TrimSpace(countText))
		if err != nil {
			return 0, fmt.Errorf("bad count in range answer: %w", err)
		}
		return count, nil
	}
	return 0, nil
}

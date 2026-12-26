// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
	"github.com/MustardSeedNetworks/roots/pkg/fileformat"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// OfflineMaxDays is the number of days allowed offline after activation.
const OfflineMaxDays = 90

// CheckInInterval is the number of days between optional check-ins.
const CheckInInterval = 30

const (
	hoursPerDay = 24
	day         = hoursPerDay * time.Hour
)

// ActivationState represents the current license activation status.
type ActivationState struct {
	LicenseKey      string    `json:"licenseKey"`
	DeviceHash      string    `json:"deviceHash"`
	Tier            int       `json:"tier"`
	ActivatedAt     time.Time `json:"activatedAt"`
	LastValidatedAt time.Time `json:"lastValidatedAt"`
	ExpiresAt       time.Time `json:"expiresAt"`
	TrialStartedAt  time.Time `json:"trialStartedAt,omitzero"`
	IsTrialMode     bool      `json:"isTrialMode"`
	Features        []string  `json:"features"`
}

// stateFormat is how this release writes an [ActivationState]. The file lies outside the
// data directory, so an earlier release meets it as a later one wrote it. The number is
// inside the seal: another way to seal the state needs another file name.
func (m *Manager) stateFormat() fileformat.Format {
	return fileformat.Format{Product: m.policy.ProductName, Number: 1, FirstUnnumbered: true}
}

// removedRecord is in the state file where a license or a trial was removed. It is
// not encrypted, so that it can still be read under another machine ID. A release
// that does not know it finds a damaged file: that grants nothing, and no trial
// replaces it.
const removedRecord = `{"removed":true}`

// ActivationResult contains the result of an activation attempt.
type ActivationResult struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	// Reason and Hint are set when a key was rejected: the typed reason and
	// the operator's next step.
	Reason Reason `json:"reason,omitempty"`
	Hint   string `json:"hint,omitempty"`
	// ExpiresAt is when the license ended, if Reason is [ReasonExpired].
	ExpiresAt     time.Time `json:"expiresAt,omitzero"`
	Tier          int       `json:"tier,omitempty"`
	DaysRemaining int       `json:"daysRemaining,omitempty"`
	IsTrialMode   bool      `json:"isTrialMode"`
}

// LoadStatus reports the standing of the persisted activation state. Every
// writer maintains it, so it describes the state the manager is acting on and
// not merely how construction went. The differences matter: a missing file is
// a fresh install and may start a trial, while a file that exists but cannot
// be used must not, because starting one overwrites it and a paid activation
// is then unrecoverable.
type LoadStatus int

const (
	// StatusLoaded means a state file was read and parsed. Whether it still
	// entitles anything is the manager's answer, not this one's.
	StatusLoaded LoadStatus = iota
	// StatusMissing means there is no license: no state file exists, or only the
	// record that one was removed.
	StatusMissing
	// StatusUnreadable means a state file exists but could not be read, or was
	// written by a later version ([fileformat.ErrNewer]).
	StatusUnreadable
	// StatusMalformed means the bytes were read but did not decrypt or parse.
	StatusMalformed
	// StatusUnverified means the state parsed but nothing vouches for it: no
	// signed token stands behind it, or it could not be written to disk. It
	// is the status a forged state file gets, and it entitles nothing.
	StatusUnverified
)

// String names the status for an operator-facing message.
func (s LoadStatus) String() string {
	switch s {
	case StatusLoaded:
		return "loaded"
	case StatusMissing:
		return "missing"
	case StatusUnreadable:
		return "unreadable"
	case StatusMalformed:
		return "malformed"
	case StatusUnverified:
		return "unverified"
	}
	return "unknown"
}

// Usable reports whether the state on disk can be acted on. An unusable state
// entitles nothing beyond the free grant and must never be replaced by an
// automatic trial: the operator holds a licence file this build cannot read,
// or one nothing vouches for — a key rotation looks exactly like a forgery
// from here — and destroying it is not the product's call.
func (s LoadStatus) Usable() bool {
	return s == StatusLoaded || s == StatusMissing
}

// Manager handles license activation and validation.
//
// Manager is safe for concurrent use. State mutations (Activate,
// Deactivate, StartTrial, CheckIn) take a write lock; reads
// (GetState, IsActivated, HasFeature, etc.) take a read lock.
// Per-feature gates in the HTTP layer call read methods on every
// request, so contention on the write path must stay rare — in
// practice activation happens once at deploy time.
type Manager struct {
	mu          sync.RWMutex
	state       *ActivationState
	fingerprint *DeviceFingerprint
	configDir   string
	trust       securedir.Options
	verifier    *Verifier
	policy      ProductPolicy
	loadStatus  LoadStatus
	loadErr     error
	// removed is set where a license or a trial was, so that there is no trial.
	removed bool
}

// NewManager creates a new license manager rooted at the default
// per-user config directory (~/.config/<policy.ConfigSubdir>/), trusting
// the account running the process.
func NewManager(v *Verifier, policy ProductPolicy) (*Manager, error) {
	homeDir, homeErr := os.UserHomeDir()
	if homeErr != nil {
		return nil, fmt.Errorf("locate the per-user config directory: %w", homeErr)
	}
	trust, trustErr := currentUserTrust()
	if trustErr != nil {
		return nil, trustErr
	}
	return NewManagerWithDir(v, policy, filepath.Join(homeDir, ".config", policy.ConfigSubdir), trust)
}

// NewManagerWithDir creates a license manager that persists state in
// configDir, an absolute path, through [securedir]: the directory and its
// ancestors must be private to the trusted set, and the state file is read
// and replaced without following a link. A directory that fails that check
// loads as StatusUnreadable, like any other state that cannot be read.
//
// trust names the service account for a machine-wide directory; see the
// package documentation.
func NewManagerWithDir(v *Verifier, policy ProductPolicy, configDir string, trust securedir.Options) (*Manager, error) {
	if v == nil {
		return nil, errors.New("a verifier is required to re-check persisted activation state")
	}
	if !filepath.IsAbs(configDir) {
		return nil, fmt.Errorf("license config directory %q is not absolute", configDir)
	}

	fp, fpErr := GenerateFingerprint()
	if fpErr != nil {
		return nil, fmt.Errorf("failed to generate fingerprint: %w", fpErr)
	}

	m := &Manager{
		state:       nil,
		fingerprint: fp,
		configDir:   filepath.Clean(configDir),
		trust:       trust,
		verifier:    v,
		policy:      policy,
	}

	dir, dirErr := securedir.Canonical(m.configDir, trust)
	if dirErr != nil {
		m.loadStatus, m.loadErr = StatusUnreadable, fmt.Errorf("license config directory: %w", dirErr)
		return m, nil
	}
	m.configDir = dir
	m.loadStatus, m.loadErr = m.loadState()
	return m, nil
}

// GetState returns the current activation state. The returned pointer
// must not be mutated by callers; treat it as read-only.
func (m *Manager) GetState() *ActivationState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.state
}

// GetFingerprint returns a copy of the immutable device fingerprint.
func (m *Manager) GetFingerprint() *DeviceFingerprint {
	fingerprint := *m.fingerprint
	return &fingerprint
}

// LoadStatus reports how the state on disk loaded. Products log it once at
// startup and fail closed to their free tier when it is not Usable.
func (m *Manager) LoadStatus() LoadStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.loadStatus
}

// LoadError returns why the state on disk could not be used, or nil. It is the
// one reason to log alongside LoadStatus.
func (m *Manager) LoadError() error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.loadErr
}

// IsActivated returns true if a valid license is active.
func (m *Manager) IsActivated() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.isActivatedLocked()
}

// HasFeature reports whether the active license includes the named
// feature. Returns false unless the license is activated AND the
// feature is in the active feature set. Active trials grant the
// trial tier's equivalent features.
//
// Per-feature gates in HTTP handlers call this on every request, so
// the lookup must stay cheap: single slice scan under RLock.
func (m *Manager) HasFeature(feature string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.isActivatedLocked() {
		return false
	}
	return slices.Contains(m.state.Features, feature)
}

// stateTrustedLocked reports whether the state in memory may be acted on. The
// state file is sealed with a key derived from the device fingerprint and a
// salt compiled into the shipped binary, both of which any local process can
// read, so the file is an attacker-controllable input. Nothing it says is an
// entitlement until loadState has traced it back to a signature or to the
// policy's own trial terms (#34).
func (m *Manager) stateTrustedLocked() bool {
	return m.state != nil && m.loadStatus == StatusLoaded
}

func (m *Manager) isActivatedLocked() bool {
	if !m.stateTrustedLocked() {
		return false
	}
	if m.state.IsTrialMode {
		return m.isTrialValidLocked()
	}
	if !m.state.ExpiresAt.IsZero() && time.Now().After(m.state.ExpiresAt) {
		return false
	}
	if m.state.DeviceHash != m.fingerprint.Hash() {
		return false
	}
	return true
}

// IsTrialValid returns true if trial period is still active.
func (m *Manager) IsTrialValid() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.isTrialValidLocked()
}

func (m *Manager) isTrialValidLocked() bool {
	if !m.stateTrustedLocked() || !m.state.IsTrialMode {
		return false
	}
	return time.Now().Before(m.trialEndLocked())
}

func (m *Manager) trialEndLocked() time.Time {
	return m.state.TrialStartedAt.Add(time.Duration(m.policy.TrialDays) * day)
}

// TrialDaysRemaining returns the days left in the trial, rounded up: it is 0
// only without a trial in force.
func (m *Manager) TrialDaysRemaining() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.trialDaysRemainingLocked()
}

func (m *Manager) trialDaysRemainingLocked() int {
	if !m.stateTrustedLocked() || !m.state.IsTrialMode {
		return 0
	}
	return daysUntil(m.trialEndLocked())
}

// StartTrial begins the trial period.
func (m *Manager) StartTrial() *ActivationResult {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.loadStatus.Usable() {
		return &ActivationResult{
			Success: false,
			Message: fmt.Sprintf(
				"License state is %s and will not be replaced; restore or re-enter the license key.",
				m.loadStatus),
			Tier: tierInvalid,
		}
	}

	if m.isActivatedLocked() && !m.state.IsTrialMode {
		return &ActivationResult{
			Success: true,
			Message: "Already activated with full license",
			Tier:    m.state.Tier,
		}
	}

	if m.state != nil && m.state.LicenseKey != "" {
		return &ActivationResult{
			Success:   false,
			Message:   "This license has expired; a trial cannot replace it.",
			Reason:    ReasonExpired,
			Hint:      ReasonExpired.Hint(),
			ExpiresAt: m.state.ExpiresAt,
			Tier:      tierInvalid,
		}
	}

	if m.state == nil && m.removed {
		return &ActivationResult{
			Success: false,
			Message: "This device has already had a license or a trial, so it cannot start a new trial.",
			Reason:  ReasonTrialUsed,
			Hint:    ReasonTrialUsed.Hint(),
			Tier:    tierInvalid,
		}
	}

	if m.state != nil && !m.state.TrialStartedAt.IsZero() {
		remaining := m.trialDaysRemainingLocked()
		if remaining <= 0 {
			return &ActivationResult{
				Success:     false,
				Message:     "Trial period has expired. Please enter a license key.",
				Tier:        tierInvalid,
				IsTrialMode: true,
			}
		}
		return &ActivationResult{
			Success:       true,
			Message:       fmt.Sprintf("Trial active: %s remaining", inDays(remaining)),
			Tier:          m.policy.TrialTier,
			DaysRemaining: remaining,
			IsTrialMode:   true,
		}
	}

	trialFeatures, _, ok := m.policy.FeaturesForTier(m.policy.TrialTier)
	if !ok {
		trialFeatures = nil
	}

	state := &ActivationState{
		LicenseKey:     "",
		DeviceHash:     m.fingerprint.Hash(),
		Tier:           m.policy.TrialTier,
		TrialStartedAt: time.Now(),
		IsTrialMode:    true,
		Features:       trialFeatures,
	}

	// The manager adopts the trial only once it is on disk, so a failed write
	// (full disk, read-only mount) leaves memory matching the file and a
	// retry can still succeed (#41).
	if saveErr := m.saveState(state); saveErr != nil {
		return &ActivationResult{
			Success: false,
			Message: fmt.Sprintf("Failed to save trial state: %v", saveErr),
			Tier:    tierInvalid,
		}
	}
	m.state = state
	m.loadStatus, m.loadErr = StatusLoaded, nil

	return &ActivationResult{
		Success:       true,
		Message:       fmt.Sprintf("Trial started! %d days of full access.", m.policy.TrialDays),
		Tier:          m.policy.TrialTier,
		DaysRemaining: m.policy.TrialDays,
		IsTrialMode:   true,
	}
}

// Activate attempts to activate a license key. A state that is not usable stays
// beside the new one, see [LoadStatus.Usable].
func (m *Manager) Activate(licenseKey string) *ActivationResult {
	info := m.verifier.Validate(licenseKey)
	if !info.Valid {
		return &ActivationResult{
			Success:   false,
			Message:   info.ErrorMsg,
			Reason:    info.Reason,
			Hint:      info.Hint,
			ExpiresAt: info.ExpiresAt,
			Tier:      tierInvalid,
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	state := &ActivationState{
		LicenseKey:      info.Key,
		DeviceHash:      m.fingerprint.Hash(),
		Tier:            info.Tier,
		ActivatedAt:     time.Now(),
		LastValidatedAt: time.Now(),
		ExpiresAt:       info.ExpiresAt,
		IsTrialMode:     false,
		Features:        info.Features,
	}

	save := m.saveState
	if !m.loadStatus.Usable() {
		save = m.replaceUnusable
	}
	if saveErr := save(state); saveErr != nil {
		return m.notSaved(state, saveErr)
	}
	m.state = state
	m.loadStatus, m.loadErr = StatusLoaded, nil

	return &ActivationResult{
		Success:       true,
		Message:       fmt.Sprintf("License activated successfully! Tier: %d", info.Tier),
		Tier:          info.Tier,
		DaysRemaining: daysUntil(info.ExpiresAt),
	}
}

// notSaved is the result after saving state failed. If only the last step failed, the new
// file is in place all the same, and the manager goes on with it.
func (m *Manager) notSaved(state *ActivationState, saveErr error) *ActivationResult {
	message := fmt.Sprintf("Failed to save activation: %v", saveErr)
	before, removed := m.state, m.removed
	m.state = nil
	status, loadErr := m.loadState()
	if m.state != nil && m.state.ActivatedAt.Equal(state.ActivatedAt) {
		m.loadStatus, m.loadErr = status, loadErr
		message = fmt.Sprintf("The license was saved, but the disk reported an error. Restart and check it. (%v)", saveErr)
	} else {
		m.state, m.removed = before, removed
	}
	return &ActivationResult{Success: false, Message: message, Tier: tierInvalid}
}

// daysUntil reports whole days left until t, rounded up so any unexpired
// licence reports at least one day. A zero t is perpetual (matching the
// IsZero() check in isActivatedLocked) and reports 0, which the result's
// omitempty drops from the wire.
func daysUntil(t time.Time) int {
	if t.IsZero() {
		return 0
	}
	return daysBetween(time.Now(), t)
}

func daysBetween(now, end time.Time) int {
	remaining := end.Sub(now)
	if remaining <= 0 {
		return 0
	}
	return int((remaining + day - time.Nanosecond) / day)
}

// Deactivate removes the current license or trial, and leaves a record that there
// was one: without it, each removal would bring a new trial. If the record cannot
// be written nothing is removed. A state that is not usable goes too, without a copy, and
// so do the copies that [Manager.Activate] kept. An uninstall deletes the directory instead.
func (m *Manager) Deactivate() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	licensePath := filepath.Join(m.configDir, m.policy.LicenseFileName)
	_, statErr := os.Lstat(licensePath)
	existed := !errors.Is(statErr, fs.ErrNotExist)
	if existed {
		if saveErr := m.writeState([]byte(removedRecord)); saveErr != nil {
			return fmt.Errorf("the license is still there, because %s could not be replaced. "+
				"Check for free disk space and that the file has the right owner and permissions, then remove the license again: %w", licensePath, saveErr)
		}
	}
	m.state, m.removed = nil, existed
	m.loadStatus, m.loadErr = StatusMissing, nil
	if err := m.removeKept(); err != nil {
		return fmt.Errorf("the license is removed, but an older one is still in %s. "+
			"Delete the files there with %s in their names: %w", m.configDir, fileformat.UnreadMark, err)
	}
	return nil
}

// CheckIn updates the last-validated timestamp on a non-trial license.
func (m *Manager) CheckIn() *ActivationResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.isActivatedLocked() {
		return &ActivationResult{
			Success: false,
			Message: "No active license to validate",
			Tier:    tierInvalid,
		}
	}
	m.state.LastValidatedAt = time.Now()
	_ = m.saveState(m.state)
	return &ActivationResult{
		Success: true,
		Message: "License validated successfully",
		Tier:    m.state.Tier,
	}
}

// NeedsCheckIn returns true if optional check-in is recommended.
func (m *Manager) NeedsCheckIn() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.state == nil || m.state.IsTrialMode {
		return false
	}
	daysSinceCheck := int(time.Since(m.state.LastValidatedAt).Hours() / hoursPerDay)
	return daysSinceCheck >= CheckInInterval
}

// loadState reads the persisted activation state and classifies the outcome.
// Only a genuinely absent file is StatusMissing; every other failure leaves the
// manager without state AND says so, so callers never read "no state" as a
// fresh install.
func (m *Manager) loadState() (LoadStatus, error) {
	licensePath := filepath.Clean(filepath.Join(m.configDir, m.policy.LicenseFileName))

	f, openErr := securedir.OpenFile(licensePath, os.O_RDONLY, m.trust)
	if openErr != nil {
		if errors.Is(openErr, fs.ErrNotExist) {
			return StatusMissing, nil
		}
		return StatusUnreadable, fmt.Errorf("open license file: %w", openErr)
	}
	defer func() { _ = f.Close() }()

	data, readErr := io.ReadAll(f)
	if readErr != nil {
		return StatusUnreadable, fmt.Errorf("read license file: %w", readErr)
	}

	if string(data) == removedRecord {
		m.removed = true
		return StatusMissing, nil
	}

	decrypted, decryptErr := m.decrypt(data)
	if decryptErr != nil {
		return StatusMalformed, reject(ReasonWrongDevice,
			fmt.Sprintf("The license file %s cannot be opened on this device.", licensePath),
			fmt.Errorf("decrypt license state: %w", decryptErr))
	}

	state := &ActivationState{}
	if decodeErr := m.stateFormat().Decode(decrypted, state); decodeErr != nil {
		if errors.Is(decodeErr, fileformat.ErrNewer) {
			return StatusUnreadable, reject(ReasonNewerVersion,
				fmt.Sprintf("The license file %s was written by a newer version.", licensePath), decodeErr)
		}
		return StatusMalformed, fmt.Errorf("license file %s: %w", licensePath, decodeErr)
	}

	m.state = state
	return m.bindStateToItsGrant(state)
}

// bindStateToItsGrant re-derives what a persisted state is allowed to grant
// instead of believing what it claims. A paid activation is re-checked against
// the Ed25519 signature that granted it, and its tier, features and expiry are
// taken from that payload; a trial's tier and features come from the policy.
// Anything left over is a forgery and is reported StatusUnverified with its
// entitlements stripped, so no exported reader — GetState included — can hand
// a caller a tier the signature never issued.
//
// The state itself is kept either way: telling an expired or unverifiable
// licence from a fresh install is what stops StartTrial from writing over one
// (#33).
func (m *Manager) bindStateToItsGrant(state *ActivationState) (LoadStatus, error) {
	if state.IsTrialMode {
		// A trial is bounded by the policy window measured from its start, so
		// a start date in the future would be a trial that never ends.
		if state.TrialStartedAt.IsZero() || state.TrialStartedAt.After(time.Now()) {
			return stripGrant(state, errors.New("trial state has no usable start time"))
		}
		features, _, ok := m.policy.FeaturesForTier(m.policy.TrialTier)
		if !ok {
			features = nil
		}
		state.Tier = m.policy.TrialTier
		state.Features = features
		return StatusLoaded, nil
	}

	// Authentic but expired stays StatusLoaded: it is a known file whose term
	// has run out, isActivatedLocked already refuses it on ExpiresAt, and
	// StartTrial owes its holder the "enter a current key" answer rather than
	// a trial written over the licence.
	info, verifyErr := m.verifier.verify(state.LicenseKey)
	if verifyErr != nil {
		return stripGrant(state, verifyErr)
	}

	state.Tier = info.Tier
	state.Features = info.Features
	state.ExpiresAt = info.ExpiresAt
	return StatusLoaded, nil
}

// stripGrant removes the entitlements a state claimed but cannot justify,
// keeping the token and timestamps that let the manager explain itself.
func stripGrant(state *ActivationState, reason error) (LoadStatus, error) {
	state.Tier = tierInvalid
	state.Features = nil
	return StatusUnverified, fmt.Errorf("license state is not backed by a valid license: %w", reason)
}

// maxState is far above the size of any state.
const maxState = 1 << 20

// replaceUnusable saves state and leaves a copy of the file that could not be used beside
// it: it may hold a license that another version can read.
func (m *Manager) replaceUnusable(state *ActivationState) error {
	sealed, err := m.seal(state)
	if err == nil {
		err = m.ensureDir()
	}
	if err != nil {
		return err
	}
	path := filepath.Join(m.configDir, m.policy.LicenseFileName)
	kept, err := fileformat.ReplacePrivate(path, sealed, maxState, m.trust)
	switch {
	case kept.Path != "": // also after an error at the very end
		slog.Default().Warn("the old license could not be used and stays beside the new one",
			"event", "license.kept", "file", kept.Path)
	case kept.Err != nil:
		slog.Default().Warn("the old license could not be read, and was replaced without a copy",
			"event", "license.not_kept", "error", kept.Err)
	}
	return err
}

// removeKept removes what replaceUnusable left: who removes a license does not want an
// older one to stay.
func (m *Manager) removeKept() error {
	root, err := m.openDir()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	entries, err := fs.ReadDir(root.FS(), ".")
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), m.policy.LicenseFileName+fileformat.UnreadMark) {
			err = errors.Join(err, root.Remove(entry.Name()))
		}
	}
	return err
}

// openDir opens the config directory. Only accounts that are trusted with it could swap it
// between this and a write by its path, which checks it again.
func (m *Manager) openDir() (*os.Root, error) {
	if _, err := securedir.Canonical(m.configDir, m.trust); err != nil {
		return nil, err
	}
	return opendir.Open(m.configDir)
}

func (m *Manager) saveState(state *ActivationState) error {
	sealed, err := m.seal(state)
	if err != nil {
		return err
	}
	return m.writeState(sealed)
}

func (m *Manager) seal(state *ActivationState) ([]byte, error) {
	data, encodeErr := m.stateFormat().Encode(state)
	if encodeErr != nil {
		return nil, fmt.Errorf("failed to encode license state: %w", encodeErr)
	}

	return m.encrypt(data)
}

// ensureDir creates a missing directory. An existing one is never re-owned or
// re-ACLed here, and WriteFile refuses it unless it is still private to the trusted set.
func (m *Manager) ensureDir() error {
	if _, statErr := os.Lstat(m.configDir); errors.Is(statErr, fs.ErrNotExist) {
		if ensureErr := securedir.Ensure(m.configDir, m.trust); ensureErr != nil {
			return fmt.Errorf("failed to create config directory: %w", ensureErr)
		}
	}
	return nil
}

// writeState replaces the state file atomically.
func (m *Manager) writeState(data []byte) error {
	if err := m.ensureDir(); err != nil {
		return err
	}

	licensePath := filepath.Join(m.configDir, m.policy.LicenseFileName)
	if writeErr := securedir.WriteFile(licensePath, data, m.trust); writeErr != nil {
		return fmt.Errorf("failed to write license file: %w", writeErr)
	}
	return nil
}

func (m *Manager) encrypt(plaintext []byte) ([]byte, error) {
	key := m.deriveKey()

	block, blockErr := aes.NewCipher(key)
	if blockErr != nil {
		return nil, fmt.Errorf("failed to create cipher: %w", blockErr)
	}
	gcm, gcmErr := cipher.NewGCM(block)
	if gcmErr != nil {
		return nil, fmt.Errorf("failed to create GCM: %w", gcmErr)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, nonceErr := io.ReadFull(rand.Reader, nonce); nonceErr != nil {
		return nil, fmt.Errorf("failed to generate nonce: %w", nonceErr)
	}

	ciphertext := gcm.Seal(nonce, nonce, plaintext, nil)
	return []byte(base64.StdEncoding.EncodeToString(ciphertext)), nil
}

func (m *Manager) decrypt(ciphertext []byte) ([]byte, error) {
	data, decodeErr := base64.StdEncoding.DecodeString(string(ciphertext))
	if decodeErr != nil {
		return nil, fmt.Errorf("failed to decode base64: %w", decodeErr)
	}

	key := m.deriveKey()
	block, blockErr := aes.NewCipher(key)
	if blockErr != nil {
		return nil, fmt.Errorf("failed to create cipher: %w", blockErr)
	}
	gcm, gcmErr := cipher.NewGCM(block)
	if gcmErr != nil {
		return nil, fmt.Errorf("failed to create GCM: %w", gcmErr)
	}

	nonceSize := gcm.NonceSize()
	if len(data) < nonceSize {
		return nil, errors.New("ciphertext too short")
	}

	nonce, ciphertextBytes := data[:nonceSize], data[nonceSize:]
	plaintext, openErr := gcm.Open(nil, nonce, ciphertextBytes, nil)
	if openErr != nil {
		return nil, fmt.Errorf("failed to decrypt: %w", openErr)
	}
	return plaintext, nil
}

func (m *Manager) deriveKey() []byte {
	data := m.fingerprint.Hash() + m.policy.EncryptionSalt
	hash := sha256.Sum256([]byte(data))
	return hash[:]
}

// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/callout"
)

// Three small files in the data directory connect the unprivileged daemon to
// the privileged update verb. The daemon writes the opt-in (from Settings)
// and the install request (from the Install button); the verb, which runs as
// root, writes the outcome of each attempt. Each is given the data
// directory's owner, so the daemon can write and replace it without root.
//
// The verb reads files the service account can write, so every read stays
// inside the data directory (a symlink out of it is refused), is capped in
// size, and is strict JSON. The account gains nothing by writing them: the
// verb installs only a newer release that passes every check.
const (
	// SettingsName holds the opt-in.
	SettingsName = "update.json"
	// RequestName is an administrator's request to install now.
	RequestName = "update-request.json"
	// StatusName is the outcome of the last update attempt.
	StatusName = "update-status.json"
)

// DefaultSource is where releases come from unless an operator names another.
const DefaultSource = "github"

const (
	maxFileBytes = 4 << 10
	// fileMode lets the service's group read the files.
	fileMode = 0o640
)

// Settings is the persisted opt-in. The zero value is the shipped default:
// nothing checked, nothing installed, from GitHub. While both are off
// nothing in the product, daemon or verb, makes a network call for updates.
type Settings struct {
	// Check lets the daemon look for a newer release and show it in the UI.
	Check bool `json:"check"`
	// Automatic lets the scheduled verb install a newer release unattended.
	Automatic bool   `json:"automatic"`
	Source    string `json:"source,omitempty"`
}

// SourceSpec returns the source to update from.
func (s Settings) SourceSpec() string {
	if s.Source == "" {
		return DefaultSource
	}
	return s.Source
}

// ErrAutomaticWithoutCheck reports settings that would install updates the
// operator has not let the product look for.
var ErrAutomaticWithoutCheck = errors.New("automatic install needs update checking on")

// Validate refuses the one combination that makes no sense: installing
// automatically while checking is off.
func (s Settings) Validate() error {
	if s.Automatic && !s.Check {
		return ErrAutomaticWithoutCheck
	}
	return nil
}

// CallsOut reports whether the settings allow any update traffic at all.
// Automatic install needs checking (Validate), so checking alone decides.
// It is half of [CalloutGate]; the other half is first-run setup.
func (s Settings) CallsOut() bool { return s.Check }

// CalloutGate is the gate every update connection passes, in the daemon and
// in the verb: open only once setupComplete reports the install claimed and
// the saved settings let the product call out. Both are read on every
// request and connection. setupComplete is required. [NewChecker] and [Due]
// use it; the verb's release.Source must be built over an http.Client whose
// Transport is this gate's.
func CalloutGate(dataDir string, setupComplete func() (bool, error)) (callout.Gate, error) {
	return callout.New(setupComplete, func() (bool, error) {
		s, err := LoadSettings(dataDir)
		return s.CallsOut(), err
	})
}

// LoadSettings reads the opt-in from dataDir. A missing file is the default.
func LoadSettings(dataDir string) (Settings, error) {
	var settings Settings
	found, err := readFile(dataDir, SettingsName, &settings)
	if err != nil || !found {
		return Settings{}, err
	}
	if err = settings.Validate(); err != nil {
		return Settings{}, fmt.Errorf("%s: %w", filepath.Join(dataDir, SettingsName), err)
	}
	return settings, nil
}

// SaveSettings replaces the opt-in in dataDir atomically.
func SaveSettings(dataDir string, settings Settings) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	return writeFile(dataDir, SettingsName, settings)
}

// Request is an administrator's request to install the newest release now.
// It names no version or source: the verb resolves and verifies the newest
// release from the saved source, exactly as a scheduled run does.
type Request struct {
	RequestedAt time.Time `json:"requestedAt"`
	// By is the account that asked, for the log.
	By string `json:"by"`
}

// SaveRequest writes an install request for the verb to pick up.
func SaveRequest(dataDir string, req Request) error {
	return writeFile(dataDir, RequestName, req)
}

// TakeRequest reads and removes the install request, so one request causes
// at most one attempt. A missing file is no request.
func TakeRequest(dataDir string) (Request, bool, error) {
	root, err := OpenDataDir(dataDir)
	if err != nil {
		return Request{}, false, err
	}
	defer root.Close()
	var req Request
	found, err := readIn(root, RequestName, &req)
	if err != nil || !found {
		return Request{}, found, err
	}
	if err = removeRequest(root); err != nil {
		return Request{}, false, err
	}
	return req, true, nil
}

// PendingRequest returns the waiting install request, without taking it.
// found is false when none is waiting.
func PendingRequest(dataDir string) (req Request, found bool, err error) {
	found, err = readFile(dataDir, RequestName, &req)
	if err != nil || !found {
		return Request{}, found, err
	}
	return req, true, nil
}

// removeRequest removes the install request, if there is one, without
// reading it: a request the verb cannot parse is still consumed.
func removeRequest(root *os.Root) error {
	if err := root.Remove(RequestName); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the update request: %w", err)
	}
	return nil
}

// Outcome is how an update attempt ended.
type Outcome string

// The outcomes the verb records.
const (
	OutcomeInstalled  Outcome = "installed"
	OutcomeUpToDate   Outcome = "up_to_date"
	OutcomeRolledBack Outcome = "rolled_back"
	OutcomeFailed     Outcome = "failed"
	OutcomeRunActive  Outcome = "run_active"
)

// Status is the outcome of the last update attempt, for the UI.
type Status struct {
	At      time.Time `json:"at"`
	Outcome Outcome   `json:"outcome"`
	From    string    `json:"from"`
	To      string    `json:"to,omitempty"`
	Error   string    `json:"error,omitempty"`
}

// maxStatusError keeps a long error from pushing the file past its cap.
const maxStatusError = 1 << 10

// SaveStatus records the outcome of an attempt.
func SaveStatus(dataDir string, st Status) error {
	if len(st.Error) > maxStatusError {
		st.Error = st.Error[:maxStatusError]
	}
	return writeFile(dataDir, StatusName, st)
}

// LoadStatus reads the last outcome. ok is false when no attempt was made.
func LoadStatus(dataDir string) (Status, bool, error) {
	var st Status
	found, err := readFile(dataDir, StatusName, &st)
	if err != nil || !found {
		return Status{}, found, err
	}
	return st, true, nil
}

// readFile decodes name in dataDir into v, strictly. found is false when the
// file does not exist.
func readFile(dataDir, name string, v any) (bool, error) {
	root, err := OpenDataDir(dataDir)
	if err != nil {
		return false, err
	}
	defer root.Close()
	return readIn(root, name, v)
}

// readIn decodes name in the opened data directory into v, strictly.
func readIn(root *os.Root, name string, v any) (bool, error) {
	file, err := root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read %s: %w", name, err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil {
		return false, fmt.Errorf("read %s: %w", name, err)
	}
	path := filepath.Join(root.Name(), name)
	if len(data) > maxFileBytes {
		return false, fmt.Errorf("%s is larger than %d bytes", path, maxFileBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err = dec.Decode(v); err != nil {
		return false, fmt.Errorf("%s is not valid: %w", path, err)
	}
	return true, nil
}

// writeFile replaces name in dataDir atomically and gives it the data
// directory's owner.
func writeFile(dataDir, name string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	root, err := OpenDataDir(dataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	// Root writes here into a directory the service account owns. A leftover
	// temp file could be a link the account planted, so it is removed and the
	// temp file created afresh: root never writes through, or chowns, a file
	// it did not just create.
	tmp := name + ".tmp"
	if err = root.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("write %s: %w", name, err)
	}
	file, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	_, err = file.Write(append(data, '\n'))
	err = errors.Join(err, file.Close())
	if err == nil {
		err = shareInDataDir(root, tmp)
	}
	if err == nil {
		err = root.Rename(tmp, name)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("write %s: %w", name, err), root.Remove(tmp))
	}
	return nil
}

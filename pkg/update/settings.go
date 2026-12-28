// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MustardSeedNetworks/roots/internal/regularfile"
	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/callout"
	"github.com/MustardSeedNetworks/roots/pkg/fileformat"
	"github.com/MustardSeedNetworks/roots/pkg/redact"
	"github.com/MustardSeedNetworks/roots/pkg/setupcode"
)

// Three small files in the data directory connect the unprivileged daemon to
// the privileged update verb. The daemon writes the choice (from Settings)
// and the install request (from the Install button); the verb, which runs as
// root, writes the outcome of each attempt. Each is given the data
// directory's owner, so the daemon can write and replace it without root.
//
// The verb reads files the service account can write, so every read stays
// inside the data directory (a symlink out of it is refused), is capped in
// size, and is strict JSON. The account gains nothing by writing them: the
// verb installs only a newer release that passes every check.
const (
	// SettingsName holds the update choice.
	SettingsName = "update.json"
	// RequestName is the waiting [Request].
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

// Mode is how far the product goes on its own about updates.
type Mode string

// The modes. There is no zero mode: an empty or unknown one is refused, so a
// settings value built from a failed read never opens the callout gate.
const (
	// ModeOff makes no update request at all: the air-gapped choice.
	ModeOff Mode = "off"
	// ModeCheck lets the daemon look for a newer release and show it, with
	// its changelog, for an administrator to install. It is the default.
	ModeCheck Mode = "check"
	// ModeAutomatic also lets the scheduled verb install a newer release
	// unattended. It is its own opt-in.
	ModeAutomatic Mode = "automatic"
)

// Settings is the persisted update choice. The shipped default, used while
// no settings file exists, is [DefaultSettings]. The zero value is invalid
// and calls out nowhere.
type Settings struct {
	Mode   Mode   `json:"mode"`
	Source string `json:"source,omitempty"`
}

// DefaultSettings is the shipped default (msn-owner-decisions §36): look for
// releases on GitHub and show them, install only when an administrator asks.
// Nothing calls out before first-run setup completes ([CalloutGate]), and the
// setup wizard records the operator's choice ([SaveSetupChoice]).
func DefaultSettings() Settings { return Settings{Mode: ModeCheck} }

// ShownSource is [Settings.SourceSpec] without the credentials a mirror's address
// can carry, for a log line, an API answer or the terminal.
func (s Settings) ShownSource() string { return redact.Address(s.SourceSpec()) }

// SourceSpec returns the source to update from. Only what downloads uses it; see
// [Settings.ShownSource].
func (s Settings) SourceSpec() string {
	if s.Source == "" {
		return DefaultSource
	}
	return s.Source
}

// ErrMode reports a mode that is none of off, check and automatic.
var ErrMode = errors.New(`update mode must be "off", "check" or "automatic"`)

// Validate refuses a mode the verb would have to guess at.
func (s Settings) Validate() error {
	switch s.Mode {
	case ModeOff, ModeCheck, ModeAutomatic:
		return nil
	default:
		return fmt.Errorf("%w, not %q", ErrMode, s.Mode)
	}
}

// CallsOut reports whether the settings allow any update traffic at all.
// It is half of [CalloutGate]; the other half is first-run setup.
func (s Settings) CallsOut() bool { return s.Mode == ModeCheck || s.Mode == ModeAutomatic }

// Automatic reports whether the scheduled verb may install unattended.
func (s Settings) Automatic() bool { return s.Mode == ModeAutomatic }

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

// LoadSettings reads the update choice from dataDir. A missing file is
// [DefaultSettings]; on any error the returned settings call out nowhere.
func LoadSettings(dataDir string) (Settings, error) {
	var settings Settings
	found, err := readFile(dataDir, SettingsName, &settings)
	if err != nil {
		return Settings{}, err
	}
	if !found {
		return DefaultSettings(), nil
	}
	if err = settings.Validate(); err != nil {
		return Settings{}, fmt.Errorf("%s: %w", filepath.Join(dataDir, SettingsName), err)
	}
	return settings, nil
}

// SaveSettings replaces the update choice in dataDir atomically. One that cannot be read
// stays beside it, as update.json.unread-<time>. If that is not possible the log says so,
// and the choice is saved all the same.
func SaveSettings(dataDir string, settings Settings) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	if _, err := LoadSettings(dataDir); err != nil {
		keepUnreadSettings(dataDir)
	}
	return writeFile(dataDir, SettingsName, settings)
}

func keepUnreadSettings(dataDir string) {
	root, err := OpenDataDir(dataDir)
	if err == nil {
		defer root.Close()
		_, err = fileformat.KeepBeside(root, SettingsName, func(aside string, data []byte) error {
			return writeIn(root, aside, data, fileMode)
		})
	}
	if err != nil {
		slog.Default().Warn("the update settings could not be read, and are replaced without a copy",
			"event", "update.settings_not_kept", "error", err)
	}
}

// SaveSetupChoice persists the operator's first-run update choice: on is
// [ModeCheck], off is [ModeOff]. On keeps a saved [ModeAutomatic]: setup runs
// after the install, and the installer's own "automatic updates" answer (the
// macOS pkg option, the deb debconf question) is the more specific choice.
// A saved source is kept. Call it before the
// install is marked claimed: a missing file reads as [DefaultSettings], so
// saving after would leave a moment in which an Off install could call out.
func SaveSetupChoice(dataDir string, choice setupcode.Updates) error {
	if err := choice.Validate(); err != nil {
		return err
	}
	settings, err := LoadSettings(dataDir)
	if err != nil {
		return err
	}
	switch {
	case choice == setupcode.UpdatesOff:
		settings.Mode = ModeOff
	case settings.Mode != ModeAutomatic:
		settings.Mode = ModeCheck
	}
	return SaveSettings(dataDir, settings)
}

// Action is what an administrator's request asks the verb to do.
type Action string

// The actions. There is no zero action.
const (
	// ActionInstall installs the newest release now.
	ActionInstall Action = "install"
	// ActionRollback restores the release, and the state, from before the
	// last update ([RollbackPoint]). It makes no network request and never
	// waits ([ErrRollbackRefused]).
	ActionRollback Action = "rollback"
)

// ErrAction reports a request whose action is neither install nor rollback.
var ErrAction = errors.New(`update request action must be "install" or "rollback"`)

// ErrTrigger reports a request that does not say who it stands for.
var ErrTrigger = errors.New(
	`update request trigger must be "request", or "automatic" for an install the scheduled run kept`)

// ErrRollbackTarget reports a rollback request that names no version.
var ErrRollbackTarget = errors.New("a rollback request must name the version it goes back to")

// Request is a request to the verb: an administrator's, or an automatic
// install the scheduled run kept because a run was active. It never chooses a
// version or source: an install resolves and verifies the newest release from
// the saved source, exactly as a scheduled run does, and a rollback restores
// only the point the verb itself kept. Admin scope, step-up and CSRF on the
// route that writes it are the product's.
//
// A daemon raises a waiting request again with [RaiseRequest].
type Request struct {
	Action Action `json:"action"`
	// Trigger is [TriggerRequest] for an administrator's request, which
	// overrides a rollback hold. [TriggerAutomatic] is an automatic install
	// that waits for a run to end; it does only what a scheduled automatic run
	// may do when it is taken.
	Trigger     Trigger   `json:"trigger"`
	RequestedAt time.Time `json:"requestedAt"`
	// AskedAt is when it was first asked for, once it was raised again since.
	AskedAt time.Time `json:"askedAt,omitzero"`
	// By is the account that asked, for the log.
	By string `json:"by"`
	// Version is the newer release a kept automatic install was waiting to
	// install when it was written, for the UI. The verb installs the newest
	// release at the time it runs. An administrator's request to install leaves it
	// empty. A rollback names the [RollbackPoint.Version] the administrator was
	// shown, and is refused if the verb kept another one.
	Version string `json:"version,omitempty"`
}

// Validate refuses an action or a trigger the verb would have to guess at.
func (r Request) Validate() error {
	if r.Action != ActionInstall && r.Action != ActionRollback {
		return fmt.Errorf("%w, not %q", ErrAction, r.Action)
	}
	if r.Trigger != TriggerRequest && (r.Trigger != TriggerAutomatic || r.Action != ActionInstall) {
		return fmt.Errorf("%w, not %q on %s", ErrTrigger, r.Trigger, r.Action)
	}
	return nil
}

// SaveRequest writes a request for the verb to pick up, replacing any that is
// waiting.
func SaveRequest(dataDir string, req Request) error {
	if err := req.Validate(); err != nil {
		return err
	}
	if req.Action == ActionRollback && req.Version == "" {
		return ErrRollbackTarget
	}
	return writeFile(dataDir, RequestName, req)
}

// TakeRequest reads and removes the request, so one request causes at most
// one attempt. A missing file is no request; one the verb cannot read or
// validate is removed and returned as an error.
func TakeRequest(dataDir string) (Request, bool, error) {
	root, err := OpenDataDir(dataDir)
	if err != nil {
		return Request{}, false, err
	}
	defer root.Close()
	req, found, err := readRequest(root)
	if !found {
		return Request{}, false, err
	}
	if rmErr := removeRequest(root); rmErr != nil || err != nil {
		return Request{}, false, errors.Join(err, rmErr)
	}
	return req, true, nil
}

// PendingRequest returns the waiting request, without taking it. found is
// false when none is waiting.
func PendingRequest(dataDir string) (req Request, found bool, err error) {
	root, err := OpenDataDir(dataDir)
	if err != nil {
		return Request{}, false, err
	}
	defer root.Close()
	req, found, err = readRequest(root)
	if err != nil || !found {
		return Request{}, false, err
	}
	return req, true, nil
}

// readRequest reads the request in the opened data directory. found is true
// whenever the file exists, even when err reports it unreadable.
func readRequest(root *os.Root) (req Request, found bool, err error) {
	if _, err = root.Lstat(RequestName); errors.Is(err, fs.ErrNotExist) {
		return Request{}, false, nil
	} else if err != nil {
		return Request{}, true, fmt.Errorf("read %s: %w", RequestName, err)
	}
	if _, err = readIn(root, RequestName, &req); err != nil {
		return req, true, err
	}
	// One location, so two reads of the same file compare equal.
	req.RequestedAt, req.AskedAt = req.RequestedAt.UTC(), req.AskedAt.UTC()
	return req, true, req.Validate()
}

// dropRequest removes the request an attempt has answered. One that replaced
// it meanwhile is left for its own attempt: what is removed is what was compared.
func dropRequest(dataDir string, answered Request) error {
	_, err := takeSame(dataDir, answered)
	return err
}

// takeSame removes the waiting request if it is still req, raised again or not.
func takeSame(dataDir string, req Request) (taken bool, err error) {
	root, err := OpenDataDir(dataDir)
	if err != nil {
		return false, err
	}
	defer root.Close()
	current, found, err := readRequest(root)
	if err != nil || !found || !current.same(req) {
		return false, err
	}
	err = removeRequest(root)
	return err == nil, err
}

// RaiseRequest is what a service calls when its last run has ended: it writes a
// waiting install again, so the trigger that watches the file takes it now. Only
// the times change, since the rest decides what the request may do. raised is
// false when none was waiting.
//
// A rollback is not raised. A run overtook it, so it is dropped, recorded as the
// last attempt of running, and returned as [ErrRollbackRefused]. That is an
// expected answer: the service logs it, and nothing has failed.
//
// The service must not save a request of its own meanwhile. One that the verb
// writes is left alone.
func RaiseRequest(dataDir, running string) (req Request, raised bool, err error) {
	req, found, err := PendingRequest(dataDir)
	if err != nil || !found {
		return Request{}, false, err
	}
	if req.Action == ActionRollback {
		err = refusedError{why: "a run started first; ask again", cause: ErrRollbackRefused}
		return Request{}, false, errors.Join(err, dropRequest(dataDir, req),
			SaveStatus(dataDir, StatusFor(time.Now(), running, "", err)))
	}
	return raise(dataDir, req)
}

// raise writes the waiting request req again, unless another one has replaced it. The service
// holds no lock of the updater's, so one that is answered between the look and the save comes
// back. The next run then finds nothing newer, or tries that release once more.
func raise(dataDir string, req Request) (Request, bool, error) {
	if now, still, err := PendingRequest(dataDir); err != nil || !still || !now.same(req) {
		return Request{}, false, err
	}
	req.AskedAt, req.RequestedAt = req.firstAsked(), time.Now().UTC()
	return req, true, SaveRequest(dataDir, req)
}

// firstAsked is when somebody asked for it, however often it was raised since.
func (r Request) firstAsked() time.Time {
	if r.AskedAt.IsZero() {
		return r.RequestedAt
	}
	return r.AskedAt
}

// same reports that both are one request: raising it changes only its times. The service can
// do that at any moment, also while an updater is working on it.
func (r Request) same(other Request) bool {
	return r.Action == other.Action && r.Trigger == other.Trigger && r.By == other.By &&
		r.Version == other.Version && r.firstAsked().Equal(other.firstAsked())
}

// rollbackExpired reports a rollback that was not taken when it was asked for, or
// one from the future: the clock was set since.
func (r Request) rollbackExpired() bool {
	age := time.Since(r.RequestedAt)
	return r.Action == ActionRollback && (age > rollbackPatience || age < -time.Minute)
}

// DropExpiredRollback removes a waiting rollback that the verb would refuse for its
// age, and records that as the last attempt of running. A service calls it whenever
// it reports on updates: if nothing on the host starts the verb, only the service can
// say so. It returns [ErrRollbackRefused] if it dropped one, an expected answer.
//
// The service must not save a request of its own meanwhile.
func DropExpiredRollback(dataDir, running string) error {
	req, found, err := PendingRequest(dataDir)
	if err != nil || !found || !req.rollbackExpired() {
		return err
	}
	if taken, takeErr := takeSame(dataDir, req); !taken {
		return takeErr
	}
	refused := refusedError{why: "nothing on this computer started it; ask again", cause: ErrRollbackRefused}
	// A run that is under way, or was cut off, says so. The service cannot hold a lock
	// against one that starts between this look and the save. Its own outcome then
	// replaces this at the end.
	last, _, err := LoadStatus(dataDir)
	if err != nil || last.Outcome == OutcomeUnsettled {
		return errors.Join(refused, err)
	}
	return errors.Join(refused, SaveStatus(dataDir, StatusFor(time.Now(), running, "", refused)))
}

// dropInstallRequest removes a saved install request, which an install asked
// for on the command line answers. A rollback request waits for its own run.
func dropInstallRequest(dataDir string) error {
	saved, found, err := PendingRequest(dataDir)
	if err != nil || !found || saved.Action != ActionInstall {
		return err
	}
	return dropRequest(dataDir, saved)
}

// removeRequest removes the request, if there is one, without reading it: a
// request the verb cannot parse is still consumed.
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
	// OutcomeRunActive is an update that waits for a run to end: a request to
	// install waits too, and [Request].Version names the release an automatic one is
	// waiting to install. An automatic run with nothing to install during a run
	// records OutcomeUpToDate or OutcomeHeld instead.
	OutcomeRunActive Outcome = "run_active"
	// OutcomePackagesBusy is an update that was not begun, because another program was
	// changing packages. It is tried again by itself: one that was asked for soon after
	// that program has ended, and an automatic one the next night.
	OutcomePackagesBusy Outcome = "packages_busy"
	// OutcomeReverted is a rollback an administrator asked for. A failed
	// update that undid itself is OutcomeRolledBack.
	OutcomeReverted Outcome = "reverted"
	// OutcomeRollbackRefused is a rollback an administrator asked for that did
	// not run and does not wait ([ErrRollbackRefused]).
	OutcomeRollbackRefused Outcome = "rollback_refused"
	// OutcomeHeld is an automatic run that found only the release an
	// administrator rolled back, or one whose update was undone
	// ([LoadUndoneUpdate]).
	OutcomeHeld Outcome = "held"
	// OutcomeUnsettled is an update or a rollback under way. One that keeps it
	// was cut short ([Status.CutShort]).
	OutcomeUnsettled Outcome = "unsettled"
)

// settleGrace is longer than any update takes to end once the service is up
// to be asked about it.
const settleGrace = 5 * time.Minute

// Status is the outcome of the last update attempt, for the UI.
type Status struct {
	At      time.Time `json:"at"`
	Outcome Outcome   `json:"outcome"`
	From    string    `json:"from"`
	// To is the release that is on or, for OutcomeHeld, OutcomeRolledBack and
	// OutcomeFailed, the one that is not. A failure that came first leaves it empty.
	To    string `json:"to,omitempty"`
	Error string `json:"error,omitempty"`
	// Cause is set for OutcomeRolledBack and OutcomeFailed. For why automatic runs
	// leave a release alone ask [LoadUndoneUpdate]: the next run replaces this.
	Cause Cause `json:"cause,omitempty"`
	// Process is the other copy's process for CauseInUse, or zero if it is not known.
	Process int `json:"process,omitempty"`
	// NextTry is set while an update that was cut off could not be finished several times.
	// No run by itself tries before it, but for the nightly one.
	NextTry time.Time `json:"nextTry,omitzero"`
	// Texts are what Error says, by code ([TextCodes]), for a page in the reader's language.
	Texts []apierr.Text `json:"texts,omitempty"`
	// Detail is the part of Error that no code covers: what the system or another program
	// said, in plain text. A page shows it as that, below its own sentences.
	Detail string `json:"detail,omitempty"`
}

// hasCause reports an outcome that has a cause.
func (st Status) hasCause() bool {
	return st.Outcome == OutcomeRolledBack || st.Outcome == OutcomeFailed
}

// CutShort reports an attempt that started and never ended, by a power failure
// say. The product then tells the operator to run `<product> update`, which
// finishes it before anything else. One that is [Status.Waiting] goes on by itself.
func (st Status) CutShort(now time.Time) bool {
	_, waits := st.Waiting()
	return st.Outcome == OutcomeUnsettled && !waits && now.Sub(st.At) > settleGrace
}

// Waiting reports why an update or a rollback is not finished yet although it goes on by
// itself. Another program is changing packages, which can keep the service down, and that the
// update was cut short is part of the text. Or it is undone, and Windows may still start the
// service, which was stopped before.
func (st Status) Waiting() (why string, ok bool) {
	return st.Error, st.Outcome == OutcomeUnsettled && st.Error != ""
}

// PuttingBack reports the release that is going back, after an update that failed or
// for a rollback that was asked for. It is older than the one it replaces, or the
// same if that one is back already; versions that cannot be compared report nothing.
// The service is down meanwhile, for minutes if there is much data. It is not
// reported before the data starts to go back, nor for a rollback that failed.
func (st Status) PuttingBack() (version string, ok bool) {
	same := strings.TrimPrefix(st.To, "v") == strings.TrimPrefix(st.From, "v")
	if st.Outcome != OutcomeUnsettled || st.To == "" || !same && !Newer(st.From, st.To) {
		return "", false
	}
	return st.To, true
}

// withLeftover is st with the reason of [Updater.leftover], or nil, in place of any
// earlier one. It follows what st says itself, and an attempt that has one is not
// under way. A failure that said nothing else is none any more once that is gone.
func (st Status) withLeftover(reason error) Status {
	own, _, noted := strings.Cut(st.Error, leftoverNote)
	own = strings.TrimSpace(own)
	if reason == nil && strings.HasPrefix(own, errRecordLost.Error()) {
		own, noted = "", true
	}
	texts, detail := textsWithout(st.Texts, textLeftover), st.Detail
	if own == "" {
		texts, detail = nil, ""
	}
	switch {
	case reason == nil && !noted:
		return st
	case reason == nil && own == "" && st.Outcome == OutcomeFailed:
		return Status{}
	case reason == nil:
		st.Error, st.Texts, st.Detail = own, texts, detail
		return st
	}
	if st.Outcome == OutcomeUnsettled {
		st.At, st.Outcome = time.Now().UTC(), OutcomeFailed
	}
	why := reason.Error()
	if strings.HasPrefix(own, errRecordLost.Error()) { // it says what to do, and why is only the cause
		why = clip(why, max(0, maxStatusError-len(own)-1))
	}
	own = clip(own, max(0, maxStatusError-len(why)-1))
	st.Error = strings.TrimSpace(own + "\n" + why)
	left, _ := textsFor(reason) // its cause is in the log
	if len(left) == 0 || (own != "" && len(texts) == 0) {
		texts, left, detail = nil, nil, "" // a part has no code, so the page shows the message with both
	}
	st.Texts, st.Detail = append(texts, left...), detail
	return st
}

// clip is s without what is past limit bytes, and without half a character.
func clip(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// maxStatusError keeps a long error from pushing the file past its cap.
const maxStatusError = 1 << 10

// SaveStatus records the outcome of an attempt. CauseFailed is what no cause means
// ([LoadStatus]) and is left out, because an earlier release, which can be the one
// that an update goes back to, refuses a file with a field it does not know.
func SaveStatus(dataDir string, st Status) error {
	if st.Cause == CauseFailed {
		st.Cause = ""
	}
	st.Error = clip(st.Error, maxStatusError)
	st.Detail = clip(st.Detail, maxDetail)
	data, err := encodeStatus(st)
	if err != nil {
		return err
	}
	return writeData(dataDir, StatusName, data)
}

// saveOutcome is SaveStatus at the end of a run. On a full disk it uses the room that is
// held for the updater's records. The next undoing holds that again.
func saveOutcome(dataDir string, st Status) error {
	err := SaveStatus(dataDir, st)
	if err == nil || !diskFull(err) {
		return err
	}
	if roomErr := errors.Join(removeData(dataDir, dataHeldName), writeOutDeleted(dataDir)); roomErr != nil {
		return errors.Join(err, roomErr)
	}
	if againErr := SaveStatus(dataDir, st); againErr != nil {
		return errors.Join(err, againErr)
	}
	return nil
}

func removeStatus(dataDir string) error { return removeFile(dataDir, StatusName) }

// removeFile removes name in dataDir if it is there.
func removeFile(dataDir, name string) error {
	root, err := OpenDataDir(dataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.Remove(name); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// LoadStatus reads the last outcome. ok is false when no attempt was made.
func LoadStatus(dataDir string) (Status, bool, error) {
	var st Status
	found, err := readFile(dataDir, StatusName, &st)
	if err != nil || !found {
		return Status{}, found, err
	}
	switch {
	case !st.hasCause():
		st.Cause = ""
	case st.Cause == "":
		st.Cause = CauseFailed
	}
	st.Texts, st.Detail = readTexts(st.Texts), detailOf(st.Detail)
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
	return readCapped(root, name, maxFileBytes, v)
}

// readCapped is readIn for a file of up to limit bytes.
func readCapped(root *os.Root, name string, limit int64, v any) (bool, error) {
	data, err := regularfile.Read(root, name, limit)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, decodeStrict(data, filepath.Join(root.Name(), name), v)
}

// records is the format of every file the updater writes for a later run, which can be
// of another release. The first one has no number. A later release gives its files one,
// and names 1 as readable for as long as this one can finish with them what it began:
// after an update is undone or gone back on, nobody else can.
//
// This release does not keep what a later one added: where it writes such a file again,
// that is gone. See [fileformat] for what must not be added that way.
var records = fileformat.Format{Product: "the updater", Number: 1, FirstUnnumbered: true}

func decodeStrict(data []byte, path string, v any) error {
	if err := records.Decode(data, v); err != nil {
		return fmt.Errorf("%s is not valid: %w", path, err)
	}
	return nil
}

// writeFile replaces name in dataDir and gives it the data directory's owner.
func writeFile(dataDir, name string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeData(dataDir, name, append(data, '\n'))
}

func writeData(dataDir, name string, data []byte) error {
	root, err := OpenDataDir(dataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	return writeIn(root, name, data, fileMode)
}

// writeIn is writeFile in the opened data directory. Root writes there into a directory
// that the service account owns: root never writes through, or gives away, a file that it
// did not just create.
func writeIn(root *os.Root, name string, data []byte, mode fs.FileMode) error {
	tmp := name + ".tmp"
	err := atomicfile.ReplaceIn(root, name, tmp, data, mode, func() error { return shareInDataDir(root, tmp) })
	if err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

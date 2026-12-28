// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/fileformat"
	"github.com/MustardSeedNetworks/roots/pkg/release"
)

// The codes of what an attempt or a check says about itself. The auth-ui package has the
// sentences. Two failures after which a person does the same share one; what differs is in
// the detail and in the log. Behind each are the names of its values, which auth-ui's test
// reads: figures of room are megabytes, and a process, program or folder can be unknown.
const (
	textInUse          = "in_use"            // process
	textNoRoom         = "no_room"           // place, need, free, more
	textPackagesBusy   = "packages_busy"     // lock, process, program
	textGoesOn         = "goes_on"           // minutes
	textStaysStopped   = "stays_stopped"     //
	textNotStarted     = "not_started"       //
	textNotRunning     = "not_running"       // version
	textStartLimit     = "start_limit"       // version, minutes
	textDisabled       = "disabled"          // service, enable
	textNotPackaged    = "not_packaged"      //
	textDataFolder     = "data_folder"       //
	textLinkInData     = "link_in_data"      // path
	textSource         = "source"            //
	textNotVerified    = "not_verified"      //
	textPackage        = "package"           //
	textNoWayBack      = "no_way_back"       //
	textAskAgain       = "ask_again"         //
	textUpdateRunning  = "update_running"    //
	textCutShort       = "cut_short"         //
	textNotUndone      = "not_undone"        // version
	textNotReplaced    = "not_replaced"      //
	textDataKept       = "data_kept"         // folder
	textSavedSince     = "saved_since"       //
	textDataLost       = "data_lost"         //
	textRunUpdate      = "run_update"        //
	textTooManyCopies  = "too_many_copies"   // folder, copies
	textNewerInstalled = "newer_installed"   // version
	textOlderData      = "older_data"        // version, dataOf
	textTriedAgain     = "tried_again"       //
	textRecordLost     = "record_lost"       //
	textCheckData      = "check_data"        // data, folder, attempt
	textLeftover       = "leftover"          // folder
	textUpdaterDown    = "updater_down"      // name
	textRequestKept    = "request_not_gone"  //
	textNotBegun       = "not_begun"         //
	textTooLong        = "packages_too_long" //
	textSavedApart     = "saved_apart"       // folder
	textKeptGone       = "kept_gone"         // version
	textKeptDamaged    = "kept_damaged"      // version
	textKeptRefused    = "kept_refused"      // version
	textNotRepaired    = "not_repaired"      // version
	textNotWhole       = "not_whole"         // version
	textInstallByHand  = "install_by_hand"   // version, later
	textDataBack       = "data_back"         //
	textDataBackIf     = "data_back_if"      // version
	textPartUnchecked  = "part_unchecked"    // version
	textCannotGoBack   = "cannot_go_back"    // version
	textBeingReplaced  = "being_replaced"    //
	textMayStart       = "may_start"         //
	textNotStopped     = "not_stopped"       //
	textStartLater     = "start_later"       //
	textNotTriedAgain  = "not_tried_again"   //
)

// TextCodes are all codes that [Status.Texts] and [Availability.Texts] can hold.
func TextCodes() []string {
	return []string{
		textInUse, textNoRoom, textPackagesBusy, textGoesOn, textStaysStopped, textNotStarted, textNotRunning,
		textStartLimit, textDisabled, textNotPackaged, textDataFolder, textLinkInData, textSource, textNotVerified,
		textPackage, textNoWayBack, textAskAgain, textUpdateRunning, textCutShort, textNotUndone, textNotReplaced,
		textDataKept, textSavedSince, textDataLost, textRunUpdate, textTooManyCopies, textNewerInstalled, textOlderData, textTriedAgain,
		textRecordLost, textCheckData, textLeftover, textUpdaterDown, textRequestKept, textNotBegun, textTooLong, textSavedApart,
		textKeptGone, textKeptDamaged, textKeptRefused, textNotRepaired, textNotWhole, textInstallByHand,
		textDataBack, textDataBackIf, textPartUnchecked, textCannotGoBack,
		textBeingReplaced, textMayStart, textNotStopped, textStartLater, textNotTriedAgain,
	}
}

const (
	// These keep a status within what is read of its file.
	maxDetail = 512
	maxValue  = 256
	maxTexts  = 16
	maxCode   = 64
)

// statusFormat is [records] for a status that has texts. A release that knows none reads
// the rest: after an update is undone it is the one that shows the status.
var statusFormat = fileformat.Format{Product: records.Product, Number: 2, ReadableFrom: 1, Reads: 1, FirstUnnumbered: true}

// sayingError is an error that also says something by code. What it wraps is described too.
type sayingError struct {
	error

	also  error // what the message says beside what error wraps, or nil
	texts []apierr.Text
}

func (e *sayingError) Unwrap() error { return e.error }

// says is err, whose message stays as it is, with the code for it and what the sentence names.
// Its sentence comes after the ones for what err wraps. The code stands for the message. An error of the system goes in wrapped, or it is lost.
func says(err error, code string, values apierr.Values) error {
	return &sayingError{error: err, texts: []apierr.Text{textOf(code, values)}}
}

// textOf leaves out a value that is empty, or too long: half a path would send a reader to
// the wrong folder. The page then takes the sentence without it, or the message. So it does
// with more values than a sentence has. The numbers it takes are the kinds that the updater
// has, and float64, which is what each of them is once read from a file.
func textOf(code string, values apierr.Values) apierr.Text {
	if len(values) > apierr.MaxValues {
		return apierr.Text{Code: code}
	}
	short := maps.Clone(values)
	for name, value := range short {
		switch v := value.(type) {
		case string:
			if short[name] = plain(v); short[name] == "" || len(v) > maxValue {
				delete(short, name)
			}
		case int, uint64, float64:
		default:
			delete(short, name)
		}
	}
	return apierr.Text{Code: code, Values: short}
}

// readTexts are the texts of a status file, which more than the updater can write to. With
// one that cannot be taken they all go, so that the page shows the message, which has all.
func readTexts(texts []apierr.Text) []apierr.Text {
	if len(texts) > maxTexts || slices.ContainsFunc(texts, func(text apierr.Text) bool { return len(text.Code) > maxCode }) {
		return nil
	}
	read := slices.Clone(texts)
	for i, text := range read {
		read[i] = textOf(text.Code, text.Values)
	}
	return read
}

// plain is s without what a terminal or a page could take for more than text.
func plain(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r != '\n' && !unicode.IsGraphic(r) {
			return -1
		}
		return r
	}, s))
}

// known are the errors that say all there is by their code. For the ones without a code the
// outcome says it, or the code of what wraps them.
var known = []struct {
	err  error
	code string
}{
	{ErrRolledBack, ""},
	{ErrRollbackRefused, ""},
	{ErrNotNewer, ""},
	{ErrRunActive, ""},
	{ErrHeld, ""},
	{ErrServiceStopped, ""},
	{ErrSuperseded, ""},
	{ErrLinkInData, ""},
	{errPackagesBusy, ""},
	{errInstallerAtWork, textPackagesBusy},
	{errMayStart, textMayStart},
	{errUntold, ""},
	{errCutTooOften, ""},
	{errStartLimit, ""},
	{errStartSilent, ""},
	{ErrUpdateRunning, textUpdateRunning},
	{ErrNoRollbackPoint, textNoWayBack},
	{ErrUnsupportedInstall, textNotPackaged},
	{ErrServiceDir, textDataFolder},
	{ErrServiceDisabled, textDisabled},
	{release.ErrVerification, textNotVerified},
	{errUpdateCutShort, textCutShort},
	{errCutShort, textCutShort},
	{errPackagesWait, textCutShort},
	{errNotBegun, textNotBegun},
	{errPackagesTooLong, textTooLong},
	{errEarlierUndone, textCutShort},
	{errLeftStopped, textCutShort},
	{errNotStarted, textNotStarted},
	{errRecordLost, textRecordLost},
	{errAnsweredSince, textNotReplaced},
}

// described is what an error says by code, and the texts of the parts that no code covers.
type described struct {
	texts []apierr.Text
	rest  []string
	known bool
}

func (d *described) add(more described) {
	d.texts = append(d.texts, more.texts...)
	d.rest = append(d.rest, more.rest...)
	d.known = d.known || more.known
}

// describe goes through err and what it wraps, one error at a time: [errors.As] would find
// the first of a kind and lose the ones around it and beside it. A part in which nothing is
// known is taken whole, so that the system's own words keep what the updater said around them.
func describe(err error) described {
	switch e := any(err).(type) {
	case *sayingError:
		inner := describe(e.error)
		if !inner.known { // its message is what the code says, so only what it wraps counts
			inner = describeAll(wrapped(e.error))
		}
		if e.also != nil {
			inner.add(describe(e.also))
		}
		inner.add(described{texts: e.texts, known: true})
		return inner
	case *noPackageError:
		found := described{texts: []apierr.Text{textOf(textCutShort, nil)}, known: true}
		found.add(describe(e.kept))
		found.add(describe(e.reason))
		found.add(described{texts: []apierr.Text{textOf(textNotWhole, apierr.Values{"version": e.version})}})
		return found
	case refusedError:
		if errors.Is(e.cause, errOtherFolder) {
			return described{rest: []string{e.Error()}} // what to do differs, and asking again is not always it
		}
		found := describe(e.cause)
		found.add(described{texts: []apierr.Text{textOf(textAskAgain, nil)}, known: true})
		return found
	case *inUseError:
		values := apierr.Values{}
		if e.pid != 0 {
			values["process"] = e.pid
		}
		return described{texts: []apierr.Text{textOf(textInUse, values)}, known: true}
	case *NoRoomError:
		return described{texts: []apierr.Text{e.text()}, known: true}
	case olderDataError:
		kept := describe(e.where.says(ErrSuperseded))
		if e.where.folder == "" {
			kept.texts = []apierr.Text{textOf(textDataLost, nil)}
		}
		older := textOf(textOlderData, apierr.Values{"version": e.to, "dataOf": e.from})
		return described{texts: append([]apierr.Text{older}, kept.texts...), known: true}
	case *StarterError:
		return described{texts: []apierr.Text{textOf(textUpdaterDown, apierr.Values{"name": e.Name})}, known: true}
	default:
		for _, one := range known {
			switch {
			case any(err) != any(one.err):
			case one.code == "":
				return described{known: true}
			default:
				return described{texts: []apierr.Text{textOf(one.code, nil)}, known: true}
			}
		}
	}
	if found := describeAll(wrapped(err)); found.known {
		return found
	}
	return described{rest: []string{err.Error()}}
}

func describeAll(errs []error) described {
	var all described
	for _, err := range errs {
		all.add(describe(err))
	}
	return all
}

// wrapped are the errors right inside err.
func wrapped(err error) []error {
	var parts []error
	switch e := any(err).(type) {
	case interface{ Unwrap() []error }:
		parts = e.Unwrap()
	case interface{ Unwrap() error }:
		parts = []error{e.Unwrap()}
	}
	return slices.DeleteFunc(slices.Clone(parts), func(part error) bool { return part == nil })
}

// textsFor is err by code, each once, and what no code covers. A code that is there with
// what it names does not come again without.
func textsFor(err error) (texts []apierr.Text, detail string) {
	if err == nil {
		return nil, ""
	}
	found := describe(err)
	for i, text := range found.texts {
		said := func(others []apierr.Text, same func(other apierr.Text) bool) bool {
			return slices.ContainsFunc(others, func(other apierr.Text) bool { return other.Code == text.Code && same(other) })
		}
		twice := said(found.texts[:i], func(other apierr.Text) bool { return maps.Equal(other.Values, text.Values) })
		better := len(text.Values) == 0 && said(found.texts, func(other apierr.Text) bool { return len(other.Values) > 0 })
		if !twice && !better {
			texts = append(texts, text)
		}
	}
	return texts, detailOf(found.rest...)
}

func detailOf(parts ...string) string {
	parts = slices.DeleteFunc(parts, func(part string) bool { return part == "" })
	return clip(plain(strings.Join(parts, "\n")), maxDetail)
}

func textsWithout(texts []apierr.Text, code string) []apierr.Text {
	return slices.DeleteFunc(slices.Clone(texts), func(text apierr.Text) bool { return text.Code == code })
}

// leftoverTexts is what st says by code about what an earlier run left: one text or none,
// and none from a release that knew no texts.
func (st Status) leftoverTexts() []apierr.Text {
	for _, text := range st.Texts {
		if text.Code == textLeftover {
			folder, _ := text.Values["folder"].(string)
			return []apierr.Text{textOf(textLeftover, apierr.Values{"folder": folder})}
		}
	}
	return nil
}

// withCodes is st with what err, whose message st has, says by code.
func (st Status) withCodes(err error) Status {
	st.Texts, st.Detail = textsFor(err)
	return st
}

// WithoutDetails is st for somebody who may not install updates, and whether it holds
// something back: paths, processes and what the system said.
func (st Status) WithoutDetails() (short Status, held bool) {
	return Status{
		At: st.At, Outcome: st.Outcome, From: st.From, To: st.To, Cause: st.Cause, NextTry: st.NextTry,
	}, st.Error != "" || st.Detail != "" || len(st.Texts) > 0 || st.Process != 0
}

// WithoutDetails is a for somebody who may not install updates, and whether the check failed.
func (a Availability) WithoutDetails() (short Availability, failed bool) {
	return Availability{
		CheckedAt: a.CheckedAt, Running: a.Running, Latest: a.Latest, Available: a.Available, NotesURL: a.NotesURL,
	}, a.Error != ""
}

// encodeStatus is st as its file holds it. What is read of a file is limited, so the codes
// are left out rather than the outcome, and the message says the same.
func encodeStatus(st Status) ([]byte, error) {
	if st.Texts == nil && st.Detail == "" {
		data, err := json.Marshal(st)
		return append(data, '\n'), err
	}
	data, err := statusFormat.Encode(st)
	if err == nil && len(data) >= maxFileBytes {
		st.Texts, st.Detail = nil, ""
		return encodeStatus(st)
	}
	return data, err
}

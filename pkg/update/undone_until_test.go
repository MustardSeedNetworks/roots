// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

const (
	day  = 24 * time.Hour
	week = 7 * day
)

// startsUntilTheLimit makes 0.29.0 go on starting, and getting on, for good.
func startsUntilTheLimit(f *fixture) {
	began := time.Now()
	f.updater.HealthTimeout = time.Minute
	f.updater.Health = func(_ context.Context, version string) error {
		if version != "0.29.0" {
			return nil
		}
		return startingAt("step", time.Since(began))
	}
}

func startsAndHangs(f *fixture) {
	f.updater.HealthTimeout = time.Minute
	f.updater.Health = func(_ context.Context, version string) error {
		if version != "0.29.0" {
			return nil
		}
		return startingAt("step", 0)
	}
}

// Each of these is an automatic update to 0.29.0 that fails.
var failures = map[update.Cause]func(*testing.T, *fixture){
	update.CauseStartLimit:  func(t *testing.T, f *fixture) { startsUntilTheLimit(f); fails(t, f) },
	update.CauseStartSilent: func(t *testing.T, f *fixture) { startsAndHangs(f); fails(t, f) },
	update.CauseFailed: func(t *testing.T, f *fixture) {
		f.healthy = func(version string) bool { return version != "0.29.0" }
		fails(t, f)
	},
	update.CauseCutShort: func(t *testing.T, f *fixture) {
		cutBefore(t, f, (*fixture).unfinished)
		settle(t, f)
	},
}

func fails(t *testing.T, f *fixture) {
	t.Helper()
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrRolledBack) {
		t.Fatalf("Run = %v, want the update undone", err)
	}
}

// replacedSomething is false also for a run that only started what a cut-off one had
// stopped.
func (f *fixture) replacedSomething() bool {
	return len(f.method.calls) != 0 && !slices.Equal(f.method.calls, []string{"start"})
}

// wantHeld checks that automatic runs leave 0.29.0 alone, or that the next one does not.
func wantHeld(t *testing.T, f *fixture, held bool) update.UndoneUpdate {
	t.Helper()
	got := wantUndone(t, f, "0.28.0", "0.29.0")
	if got.Held(time.Now()) != held {
		t.Errorf("%+v is held = %v, want %v", got, !held, held)
	}
	if !held {
		return got
	}
	f.method.calls = nil
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) || f.replacedSomething() {
		t.Errorf("Run = %v with calls %v, want ErrHeld", err, f.method.calls)
	}
	return wantUndone(t, f, "0.28.0", "0.29.0") // as that run left it
}

// A release that does not get done with its start waits for a newer one. After any
// other failure the machine may be at fault, so it is tried once a week.
func TestAHoldLastsAWeekUnlessTheReleaseDidNotStart(t *testing.T) {
	for cause, fail := range failures {
		t.Run(string(cause), func(t *testing.T) {
			f := beforeUpdate(t)
			synctest.Test(t, func(t *testing.T) {
				fail(t, f)
				if cause == update.CauseCutShort {
					fail(t, f)
				}
				got := wantHeld(t, f, true)
				if got.Cause != cause {
					t.Fatalf("held for %q, want %q", got.Cause, cause)
				}
				if cause == update.CauseStartLimit || cause == update.CauseStartSilent {
					time.Sleep(1000 * day)
					if got = wantHeld(t, f, true); !got.Until.IsZero() {
						t.Errorf("it is to be tried again on %s", got.Until)
					}
					return
				}
				for range 2 { // the attempt after a week is like the first
					if left := time.Until(got.Until); left <= 0 || left > week {
						t.Fatalf("held until %s, in %s", got.Until, left)
					}
					time.Sleep(time.Until(got.Until) - time.Second)
					wantHeld(t, f, true)
					time.Sleep(time.Second)
					wantHeld(t, f, false)
					fail(t, f)
					got = wantHeld(t, f, true)
				}
				time.Sleep(week)
				f.healthy = func(string) bool { return true }
				if version, err := f.updater.Run(t.Context()); err != nil || version != "0.29.0" {
					t.Fatalf("Run = %q, %v; want 0.29.0", version, err)
				}
				f.assertNothingOnRecord(t)
			})
		})
	}
}

// An attempt after the week that ends before anything was replaced did not try the
// release: the next run does.
func TestAnAttemptThatEndsEarlyDoesNotRenewTheHold(t *testing.T) {
	for name, broken := range endsEarly {
		t.Run(name, func(t *testing.T) {
			f := beforeUpdate(t)
			synctest.Test(t, func(t *testing.T) {
				failures[update.CauseFailed](t, f)
				before, _ := f.onRecord(t)
				time.Sleep(week)
				broken(t, f)
				if _, err := f.updater.Run(t.Context()); err == nil || errors.Is(err, update.ErrHeld) || f.unfinished() {
					t.Fatalf("Run = %v, want it to end before anything was replaced", err)
				}
				if got, _ := f.onRecord(t); got != before {
					t.Errorf("on record %+v, want %+v", got, before)
				}
				if got := wantHeld(t, f, false); got != before {
					t.Errorf("shown %+v, want %+v", got, before)
				}
			})
		})
	}
}

func TestCutsFurtherApartThanAWeekAreNotInARow(t *testing.T) {
	f := beforeUpdate(t)
	synctest.Test(t, func(t *testing.T) {
		cut := failures[update.CauseCutShort]
		cut(t, f)
		time.Sleep(week)
		cut(t, f)
		wantUndone(t, f, "0.28.0", "")
		time.Sleep(week - time.Minute)
		cut(t, f)
		wantHeld(t, f, true)
	})
}

// The clock was ahead when the record was written, and is right again.
func TestAClockThatWasAheadHoldsForAWeek(t *testing.T) {
	f := beforeUpdate(t)
	synctest.Test(t, func(t *testing.T) {
		failures[update.CauseFailed](t, f)
		undone, _ := f.onRecord(t)
		undone.At, undone.Until = undone.At.Add(400*day), undone.Until.Add(400*day)
		f.putOnRecord(t, "undone.json", undone)
		end := time.Now().Add(week)
		for time.Now().Before(end) {
			if got := wantHeld(t, f, true); !got.Until.Equal(end) {
				t.Errorf("held until %s, want %s", got.Until, end)
			}
			time.Sleep(day)
		}
		wantHeld(t, f, false)
		fails(t, f)
		if got := wantHeld(t, f, true); !got.Until.Equal(time.Now().Add(week)) {
			t.Errorf("held until %s", got.Until)
		}
	})
}

// A machine without a clock of its own starts in the past, and its clock is put right
// a little later. A run at either time leaves the release alone until the date.
func TestAClockThatIsBehindAtEveryStart(t *testing.T) {
	f := beforeUpdate(t)
	synctest.Test(t, func(t *testing.T) {
		failures[update.CauseFailed](t, f)
		end := time.Now().Add(week)
		// The clock here only goes on, so the dates on record move against it.
		const behind = 90 * day
		for time.Now().Before(end) {
			f.moveRecord(t, behind)
			wantHeld(t, f, true)
			f.moveRecord(t, -behind)
			if got := wantHeld(t, f, true); !got.Until.Equal(end) {
				t.Errorf("held until %s, want %s", got.Until, end)
			}
			time.Sleep(day)
		}
		wantHeld(t, f, false)
	})
}

// The clock was wrong more than once. No hold lasts longer than a week for it, and
// the one after a further attempt is a whole one.
func TestAClockThatIsPutBackTwice(t *testing.T) {
	f := beforeUpdate(t)
	synctest.Test(t, func(t *testing.T) {
		failures[update.CauseFailed](t, f)
		f.moveRecord(t, 400*day)
		wantHeld(t, f, true)
		f.moveRecord(t, 50*day)
		if got := wantHeld(t, f, true); !got.Until.Equal(time.Now().Add(week)) {
			t.Errorf("held until %s after the second time", got.Until)
		}
		time.Sleep(week)
		cutBefore(t, f, (*fixture).unfinished)
		fails(t, f)
		f.moveRecord(t, day)
		if got := wantHeld(t, f, true); !got.Until.Equal(time.Now().Add(week)) {
			t.Errorf("held until %s after another attempt", got.Until)
		}
	})
}

// moveRecord moves every date in the record.
func (f *fixture) moveRecord(t *testing.T, by time.Duration) {
	t.Helper()
	var record map[string]any
	b, err := os.ReadFile(filepath.Join(rollbackDir(f), "undone.json"))
	if err = errors.Join(err, json.Unmarshal(b, &record)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"at", "until", "capped"} {
		if date, ok := record[name].(string); ok {
			was, err := time.Parse(time.RFC3339Nano, date)
			if err != nil {
				t.Fatal(err)
			}
			record[name] = was.Add(by)
		}
	}
	f.putOnRecord(t, "undone.json", record)
}

// The first cut is on record with a time that lies ahead: the clock is behind since.
func TestACutThatSeemsToLieAheadCounts(t *testing.T) {
	f := beforeUpdate(t)
	cutBefore(t, f, beforeItIsOn["while the data is copied"])
	f.putOnRecord(t, "begun.json", map[string]any{"version": "0.29.0", "at": time.Now().UTC().Add(90 * day)})
	failures[update.CauseCutShort](t, f)
	if left := time.Until(wantHeld(t, f, true).Until); left > week {
		t.Errorf("held for %s", left)
	}
}

func (f *fixture) putOnRecord(t *testing.T, name string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(rollbackDir(f), name), string(b))
}

// What makes a record one that the updater did not write, or not all of it.
var unusable = map[string]func(t *testing.T, path string) error{
	"that others can write": func(t *testing.T, path string) error {
		if runtime.GOOS == "windows" {
			t.Skip("the folder is refused with all that is in it")
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		return os.Chmod(path, info.Mode().Perm()|0o020)
	},
	"that is a link": func(t *testing.T, path string) error {
		if runtime.GOOS == "windows" {
			t.Skip("the folder is refused with all that is in it")
		}
		return errors.Join(os.Rename(path, path+".real"), os.Symlink(path+".real", path))
	},
	"that ends too soon": func(_ *testing.T, path string) error { return os.Truncate(path, 20) },
	"that is too large": func(_ *testing.T, path string) error {
		b, err := os.ReadFile(path)
		return errors.Join(err, os.WriteFile(path, append(bytes.Repeat([]byte(" "), 1<<20), b...), 0o600))
	},
	"of a later release's format": func(_ *testing.T, path string) error {
		b, err := os.ReadFile(path)
		return errors.Join(err, os.WriteFile(path, bytes.Replace(b, []byte("{"), []byte(`{"new":1,`), 1), 0o600))
	},
}

func TestARecordThatCannotBeUsedHoldsNothing(t *testing.T) {
	for name, spoil := range unusable {
		t.Run(name, func(t *testing.T) { ignoredOnce(t, spoil) })
	}
}

// CI runs this one as root too: only root can give a file to another account.
func TestARecordOfAnUntrustedOwnerHoldsNothing(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	ignoredOnce(t, func(_ *testing.T, path string) error { return os.Chown(path, 1, 1) })
}

// ignoredOnce checks that a record that spoil was at neither holds a release nor
// stays: the updates after it are on record as ever.
func ignoredOnce(t *testing.T, spoil func(*testing.T, string) error) {
	t.Helper()
	for record, before := range map[string]func(*testing.T, *fixture){
		"undone.json": failures[update.CauseFailed],
		"begun.json":  failures[update.CauseCutShort],
	} {
		t.Run(record, func(t *testing.T) {
			f := beforeUpdate(t)
			before(t, f)
			if err := spoil(t, filepath.Join(rollbackDir(f), record)); err != nil {
				t.Fatal(err)
			}
			var log bytes.Buffer
			f.updater.Log = slog.New(slog.NewTextHandler(&log, nil))
			failures[update.CauseCutShort](t, f)
			if got, held := f.updater.HeldBack(); held {
				t.Errorf("held by %+v", got)
			}
			failures[update.CauseCutShort](t, f)
			if got := wantHeld(t, f, true); got.Cause != update.CauseCutShort {
				t.Errorf("held for %q", got.Cause)
			}
			if got := strings.Count(log.String(), "level=WARN msg=\"the record of an earlier update is ignored\""); got != 1 {
				t.Errorf("%d warnings, want one:\n%s", got, log.String())
			}
		})
	}
}

func TestARecordThatCannotBeUsedGoesWithAnUpdateThatEndsEarly(t *testing.T) {
	for name, broken := range endsEarly {
		t.Run(name, func(t *testing.T) {
			f := undone(t)
			if err := os.Truncate(filepath.Join(rollbackDir(f), "undone.json"), 20); err != nil {
				t.Fatal(err)
			}
			broken(t, f)
			if _, err := f.updater.Run(t.Context()); err == nil || errors.Is(err, update.ErrHeld) || f.unfinished() {
				t.Fatalf("Run = %v, want it to end before anything was replaced", err)
			}
			f.assertNothingOnRecord(t)
		})
	}
}

// The timer's run that skips a held release says so once, where a warning is seen.
func TestASkippedReleaseIsLoggedOnce(t *testing.T) {
	f := undone(t)
	var log bytes.Buffer
	f.updater.Log = slog.New(slog.NewTextHandler(&log, nil))
	if err := update.RunScheduled(t.Context(), f.updater); err != nil {
		t.Fatal(err)
	}
	if got := log.String(); strings.Count(got, "level=WARN") != 1 || strings.Count(got, "reason=held") != 1 || !strings.Contains(got, "tried again after") {
		t.Errorf("logged:\n%s", got)
	}
	if st, _, err := update.LoadStatus(f.dataDir); err != nil || st.Outcome != update.OutcomeHeld || st.To != "0.29.0" {
		t.Errorf("status %+v, %v", st, err)
	}
}

// The second update in a row is cut off once it is held and before the page knows.
func TestACutBeforeThePageKnowsOfTheHold(t *testing.T) {
	f := beforeUpdate(t)
	failures[update.CauseCutShort](t, f)
	cutWhen(t, f, func() bool { _, held := f.onRecord(t); return held })
	if len(f.method.calls) > 0 && f.method.calls[len(f.method.calls)-1] == "stop" {
		t.Fatal("it was cut off too late")
	}
	wantUndone(t, f, "0.28.0", "")
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrHeld) {
		t.Fatalf("Run = %v, want ErrHeld", err)
	}
	wantHeld(t, f, true)
}

// An update that ends early is cut off before it has taken back what it recorded.
// The release is then held as after any two cuts, and no longer.
func TestACutWhileTheRecordIsTakenBack(t *testing.T) {
	for _, first := range []update.Cause{update.CauseCutShort, update.CauseFailed} {
		t.Run(string(first), func(t *testing.T) {
			f := beforeUpdate(t)
			synctest.Test(t, func(t *testing.T) {
				failures[first](t, f)
				if first == update.CauseFailed {
					time.Sleep(week)
				}
				f.method.failStop = f.method.stops + 1
				f.method.calls = nil
				cutWhen(t, f, func() bool { return f.method.stops == f.method.failStop })
				if got := wantHeld(t, f, true); got.Until != time.Now().UTC().Add(week) {
					t.Errorf("held until %s", got.Until)
				}
				time.Sleep(week)
				f.healthy = func(string) bool { return true }
				if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
					t.Fatalf("Run = %q, %v; want 0.29.0", got, err)
				}
				f.assertNothingOnRecord(t)
			})
		})
	}
}

// The release is on, and the power goes before its record does.
func TestACutBeforeTheRecordOfAnInstalledReleaseGoes(t *testing.T) {
	f := undone(t)
	f.healthy = func(string) bool { return true }
	if err := update.SaveRequest(f.dataDir, update.Request{
		Action: update.ActionInstall, Trigger: update.TriggerRequest, Version: "0.29.0",
	}); err != nil {
		t.Fatal(err)
	}
	attempts := filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*", "attempt.json")
	cutWhen(t, f, func() bool {
		open, err := filepath.Glob(attempts)
		return err == nil && len(open) == 0 && slices.Contains(f.method.calls, "apply v0.29.0")
	})
	if _, held := f.onRecord(t); !held {
		t.Fatal("it was cut off too late")
	}
	f.updater.Running = "0.29.0"
	wantUndone(t, f, "0.29.0", "")
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.29.0" {
		t.Fatalf("Run = %q, %v; want the way back from 0.29.0 kept", got, err)
	}
	f.assertNothingOnRecord(t)
	if _, err := f.updater.Run(t.Context()); !errors.Is(err, update.ErrNotNewer) {
		t.Fatalf("Run = %v, want nothing to install", err)
	}
	f.updater.Source = fakeSource{latest: "v0.30.0"}
	if got, err := f.updater.Run(t.Context()); err != nil || got != "0.30.0" {
		t.Fatalf("Run = %q, %v; want 0.30.0", got, err)
	}
	f.assertNothingOnRecord(t)
}

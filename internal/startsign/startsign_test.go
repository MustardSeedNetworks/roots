// SPDX-License-Identifier: BUSL-1.1

package startsign

import (
	"bytes"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// as makes this process a service that says what it has to say to say.
func as(t *testing.T, say func(Sign) error, mark func() error) {
	t.Helper()
	current.Store(&service{say: say, mark: mark, sign: Sign{Process: Process{PID: 7, Created: 9}}})
	t.Cleanup(func() { current.Store(nil) })
}

func TestAStartSaysHowItGoes(t *testing.T) {
	var said []Sign
	as(t, func(s Sign) error { said = append(said, s); return nil }, nil)
	Step("updating the database")
	Step("updating the database")
	Step("")
	Serves()
	Step("too late")
	Serves()
	who := Process{PID: 7, Created: 9}
	want := []Sign{
		{Process: who, Beat: 1, Step: "updating the database"},
		{Process: who, Beat: 2, Step: "updating the database"},
		{Process: who, Beat: 3},
		{Process: who, Beat: 4, Serves: true},
	}
	if !slices.Equal(said, want) {
		t.Errorf("said %+v\nwant %+v", said, want)
	}
}

func TestASignThatCannotBeWrittenIsLoggedOnce(t *testing.T) {
	var log bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	synctest.Test(t, func(t *testing.T) {
		tries := 0
		as(t, func(Sign) error { tries++; return errors.New("access is denied") }, nil)
		Step("one")
		Step("two")
		Serves()
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := strings.Count(log.String(), "access is denied"); got != 1 || tries != 3+servesRetries {
			t.Errorf("%d tries, logged %d times, want %d and once: %s", tries, got, 3+servesRetries, &log)
		}
	})
}

// An installer that never hears that the service serves undoes a good upgrade.
func TestThatTheServiceServesIsSaidAgainAfterAFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var said []Sign
		tries := 0
		as(t, func(s Sign) error {
			if tries++; tries == 1 {
				return errors.New("access is denied")
			}
			said = append(said, s)
			return nil
		}, nil)
		start := time.Now()
		Serves()
		if held := time.Since(start); held != 0 {
			t.Errorf("the service was held up for %s", held)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		Serves()
		if tries != 2 || len(said) != 1 || !said[0].Serves {
			t.Errorf("%d tries, said %+v; want a second one that says it", tries, said)
		}
	})
}

func TestDataThatChangeAreRecordedFirst(t *testing.T) {
	refused := errors.New("the disk is full")
	as(t, func(Sign) error { return nil }, func() error { return refused })
	if err := DataChanges(); !errors.Is(err, refused) {
		t.Errorf("DataChanges() = %v, want %v", err, refused)
	}
}

func TestAProcessThatIsNoServiceSaysNothing(t *testing.T) {
	Step("one")
	Serves()
	if err := DataChanges(); err != nil {
		t.Error(err)
	}
}

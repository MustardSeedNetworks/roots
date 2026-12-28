// SPDX-License-Identifier: BUSL-1.1

package startsign

import (
	"bytes"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
)

// as makes this process a service that says what it has to say to say.
func as(t *testing.T, say func(Sign) error, mark func() error) {
	t.Helper()
	current.Store(&service{say: say, mark: mark, sign: Sign{PID: 7, Created: 9}})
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
	want := []Sign{
		{PID: 7, Created: 9, Beat: 1, Step: "updating the database"},
		{PID: 7, Created: 9, Beat: 2, Step: "updating the database"},
		{PID: 7, Created: 9, Beat: 3},
		{PID: 7, Created: 9, Beat: 4, Serves: true},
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
	tries := 0
	as(t, func(Sign) error { tries++; return errors.New("access is denied") }, nil)
	Step("one")
	Step("two")
	Serves()
	if got := strings.Count(log.String(), "access is denied"); got != 1 || tries != 3 {
		t.Errorf("%d tries, logged %d times, want 3 and once: %s", tries, got, &log)
	}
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

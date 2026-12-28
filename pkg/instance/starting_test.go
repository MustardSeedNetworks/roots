// SPDX-License-Identifier: BUSL-1.1

package instance_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
)

func starting(t *testing.T, dir string) instance.Info {
	t.Helper()
	info, held, err := instance.Probe(dir)
	if err != nil || !held {
		t.Fatalf("Probe = held %v, %v", held, err)
	}
	return info
}

func TestAHolderSaysWhatItIsDoing(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		lock, err := instance.Acquire(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = lock.Release() }()
		if got := starting(t, dir); got.Starting != (instance.Starting{}) {
			t.Errorf("before it says anything: %+v", got)
		}

		if err = lock.SetStarting("copying the database"); err != nil {
			t.Fatal(err)
		}
		first := starting(t, dir)
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := starting(t, dir); got != first {
			t.Errorf("a step that does not get on says %+v after a minute, and %+v before", got, first)
		}
		lock.Advance()
		time.Sleep(6 * time.Second)
		synctest.Wait()
		later := starting(t, dir)
		if first.Starting.Step != "copying the database" || later.Starting.Step != first.Starting.Step ||
			later.Starting.Beat <= first.Starting.Beat || later.Port != 0 || later.PID != os.Getpid() {
			t.Errorf("before and after it got on it says %+v and %+v", first, later)
		}

		if err = lock.SetStarting("step 2"); err != nil {
			t.Fatal(err)
		}
		if got := starting(t, dir); got.Starting.Step != "step 2" || got.Starting.Beat <= later.Starting.Beat {
			t.Errorf("the next step reads %+v", got)
		}

		if err = lock.Publish(netip.MustParseAddrPort("10.44.40.22:8445"), "AB:CD"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := starting(t, dir); got.Starting != (instance.Starting{}) || got.Dial() != "10.44.40.22:8445" || got.Certificate != "AB:CD" {
			t.Errorf("once it listens: %+v", got)
		}
	})
}

// A release up to roots 0.77 reads everything behind the address as one step.
func TestAStepAfterListeningLeavesNoCertificateBehind(t *testing.T) {
	dir := t.TempDir()
	lock, err := instance.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Release() }()
	if err = lock.Publish(netip.MustParseAddrPort("127.0.0.1:8445"), "AB:CD"); err != nil {
		t.Fatal(err)
	}
	if err = lock.SetStarting("stopping"); err != nil {
		t.Fatal(err)
	}
	record, err := os.ReadFile(filepath.Join(dir, instance.LockFileName))
	if err != nil {
		t.Fatal(err)
	}
	var step instance.Starting
	if err = json.Unmarshal(record[64+128:], &step); err != nil || step.Step != "stopping" {
		t.Errorf("an earlier release reads the step %+v, %v", step, err)
	}
	if got := starting(t, dir); got.Certificate != "" || got.Starting.Step != "stopping" {
		t.Errorf("Probe = %+v, want the step alone", got)
	}
}

func TestAStepIsOneShortPrintableLine(t *testing.T) {
	dir := t.TempDir()
	lock, err := instance.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Release() }()
	for _, step := range []string{"", "  ", "a\nb", "a\x1b[31mb", "a\u202eb", "a\xffb\x00", strings.Repeat("x", 101)} {
		if err = lock.SetStarting(step); err == nil {
			t.Errorf("SetStarting(%q) was taken", step)
		}
	}
	for _, step := range []string{"Größe der Datenbank, 3 von 5", strings.Repeat("<", 100), strings.Repeat("\U0001f600", 100)} {
		if err = lock.SetStarting(step); err != nil {
			t.Errorf("SetStarting(%q) = %v", step, err)
		}
		if got := starting(t, dir).Starting.Step; got != step {
			t.Errorf("it reads %q, want %q", got, step)
		}
	}
}

// The file is the service's, so what it holds need not come from SetStarting.
func TestWhatTheLockFileSaysOfAStart(t *testing.T) {
	const first = `{"pid":7,"port":0,"s":1}`
	for name, tc := range map[string]struct {
		first, third string
		want         instance.Starting
	}{
		"whole":                    {first, `{"step":"step 2","beat":4}`, instance.Starting{Step: "step 2", Beat: 4}},
		"torn":                     {first, `{"step":"step 2","be`, instance.Starting{}},
		"two halves":               {first, `{"step":"step 2","beat":4}7}`, instance.Starting{}},
		"left by an earlier start": {`{"pid":7,"port":0}`, `{"step":"step 2","beat":4}`, instance.Starting{}},
		"missing":                  {first, "", instance.Starting{}},
		"not printable":            {first, `{"step":"a\u001b[2J\nb\u202e","beat":4}`, instance.Starting{Step: "a?[2J?b?", Beat: 4}},
		"long":                     {first, `{"step":"` + strings.Repeat("x", 500) + `","beat":4}`, instance.Starting{Step: strings.Repeat("x", 100), Beat: 4}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			lock, err := instance.Acquire(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = lock.Release() }()
			// Not truncated: Windows keeps the lock at an offset far behind this.
			overwrite(t, dir, fmt.Sprintf("%-192s%-704s", fmt.Sprintf("%-64s", tc.first), tc.third))
			if got := starting(t, dir); got.PID != 7 || got.Starting != tc.want {
				t.Errorf("it reads %+v, want the start %+v", got, tc.want)
			}
		})
	}
}

func overwrite(t *testing.T, dir, content string) {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(dir, instance.LockFileName), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString(content)
	if err = errors.Join(err, file.Close()); err != nil {
		t.Fatal(err)
	}
}

func TestTheBeatEndsWithTheLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lock, err := instance.Acquire(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err = lock.SetStarting("a step"); err != nil {
			t.Fatal(err)
		}
		if err = lock.Release(); err != nil {
			t.Fatal(err)
		}
		if err = lock.SetStarting("another"); !errors.Is(err, instance.ErrReleased) {
			t.Errorf("SetStarting after Release = %v", err)
		}
	}) // which waits for the goroutine of the beat to end
}

// The updater of a release before this reads the first block alone.
func TestAnEarlierReleaseReadsAStartingHolder(t *testing.T) {
	dir := t.TempDir()
	lock, err := instance.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Release() }()
	if err = lock.SetStarting("updating the database, step 3 of 5"); err != nil {
		t.Fatal(err)
	}
	record, err := os.ReadFile(filepath.Join(dir, instance.LockFileName))
	if err != nil {
		t.Fatal(err)
	}
	var seen struct{ PID, Port int }
	if err = json.Unmarshal(record[:64], &seen); err != nil || seen.PID != os.Getpid() || seen.Port != 0 {
		t.Errorf("it reads %+v, %v", seen, err)
	}

	// After a rollback it writes its own block, or two, over what was there.
	for _, release := range []string{
		fmt.Sprintf("%-64s", `{"pid":7,"port":0}`),
		fmt.Sprintf("%-64s%-128s", `{"pid":7,"port":8445,"a":1}`, "10.44.40.22"),
	} {
		overwrite(t, dir, release)
		if got := starting(t, dir); got.PID != 7 || got.Starting != (instance.Starting{}) {
			t.Errorf("over it, an earlier release wrote %q, and it reads %+v; want no start", release, got)
		}
	}
}

func TestDataMayChangeOnlyUnderTheLock(t *testing.T) {
	t.Parallel()
	lock, err := instance.Acquire(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = lock.DataChanges(); err != nil {
		t.Errorf("outside a service: %v", err)
	}
	if err = lock.Release(); err != nil {
		t.Fatal(err)
	}
	if err = lock.DataChanges(); !errors.Is(err, instance.ErrReleased) {
		t.Errorf("after Release: %v, want %v", err, instance.ErrReleased)
	}
}

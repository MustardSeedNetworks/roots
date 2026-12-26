// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func holdFixture(t *testing.T) (Product, string) {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return Product{Name: "widget"}, dataDir
}

func TestHoldDataKeepsUpdatesAway(t *testing.T) {
	p, dataDir := holdFixture(t)
	release, err := HoldData(p, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if active, lockErr := runLockHeld(dataDir); lockErr != nil || !active {
		t.Errorf("an update could start: held %v, %v", active, lockErr)
	}
	if _, err = HoldData(p, dataDir); !errors.Is(err, ErrDataInUse) {
		t.Errorf("a second command: %v, want ErrDataInUse", err)
	}
	release()
	if active, lockErr := runLockHeld(dataDir); lockErr != nil || active {
		t.Errorf("an update still cannot start: held %v, %v", active, lockErr)
	}
}

// A refusal leaves the lock free, or the update that has to be finished could
// not be.
func TestHoldDataRefusals(t *testing.T) {
	t.Run("half replaced", func(t *testing.T) {
		p, dataDir := holdFixture(t)
		if err := os.WriteFile(filepath.Join(dataDir, MixedName), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := HoldData(p, dataDir); !errors.Is(err, ErrStateMixed) {
			t.Errorf("got %v, want ErrStateMixed", err)
		}
		if active, err := runLockHeld(dataDir); err != nil || active {
			t.Errorf("the lock is still held: %v, %v", active, err)
		}
	})
	t.Run("unfinished", func(t *testing.T) {
		p, dataDir := holdFixture(t)
		u, err := lookAt(p, dataDir, "", TestDataDirTrust(t))
		if err != nil {
			t.Fatal(err)
		}
		work, err := u.stagingDir(attempt{From: "1.2.0", To: "1.3.0"})
		if err == nil {
			err = u.markAttempt(work, attempt{From: "1.2.0", To: "1.3.0"})
		}
		if err != nil {
			t.Fatal(err)
		}
		if err = CheckFinished(p, dataDir, u.DataDirTrust); !errors.Is(err, ErrUnfinished) {
			t.Errorf("got %v, want ErrUnfinished", err)
		}
		if exists(filepath.Join(dataDir, RunLockName)) {
			t.Error("the check created the run lock")
		}
		release, err := HoldData(p, dataDir)
		if err != nil {
			t.Fatalf("reading: %v", err)
		}
		release()
		ended, err := u.holdRunning()
		if err != nil {
			t.Fatal(err)
		}
		if err = CheckFinished(p, dataDir, u.DataDirTrust); !errors.Is(err, ErrDataInUse) {
			t.Errorf("while it runs: %v, want ErrDataInUse", err)
		}
		ended()
	})
}

func TestHoldDataBeforeThereIsAny(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	release, err := HoldData(Product{Name: "widget"}, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if _, err = os.Lstat(dataDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("it made the data directory: %v", err)
	}
}

// The service's account does not see the updater's folder, only what is in the data.
func TestCheckFinishedGoesByTheDataForTheService(t *testing.T) {
	for name, plant := range map[string]func(dataDir string) error{
		"the status": func(dataDir string) error {
			return SaveStatus(dataDir, Status{At: time.Now().UTC(), Outcome: OutcomeUnsettled, From: "1.2.0", To: "1.3.0"})
		},
		"the room":         func(dataDir string) error { return os.WriteFile(filepath.Join(dataDir, undoRoomName), nil, 0o600) },
		"the mark":         func(dataDir string) error { return os.WriteFile(filepath.Join(dataDir, unansweredName), nil, 0o600) },
		"the updater's":    func(dataDir string) error { return os.WriteFile(filepath.Join(dataDir, undoingName), nil, 0o600) },
		"nothing":          nil,
		"one it has taken": func(dataDir string) error { return os.WriteFile(filepath.Join(dataDir, answeredName), nil, 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			p, dataDir := holdFixture(t)
			if plant != nil {
				if err := plant(dataDir); err != nil {
					t.Fatal(err)
				}
			}
			want := !Privileged() && plant != nil && name != "one it has taken"
			err := CheckFinished(p, dataDir, TestDataDirTrust(t))
			if errors.Is(err, ErrUnfinished) != want || want && !strings.Contains(err.Error(), p.runUpdate()) {
				t.Errorf("CheckFinished = %v, want a refusal: %v", err, want)
			}
		})
	}
}

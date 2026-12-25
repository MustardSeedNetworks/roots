// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestFingerprintCacheConcurrentAndCopySafe(t *testing.T) {
	t.Parallel()

	var cache fingerprintCache
	var calls atomic.Int32
	generate := func() (DeviceFingerprint, error) {
		call := calls.Add(1)
		return DeviceFingerprint{
			machineID: fmt.Sprintf("machine %d", call),
			Platform:  "test",
		}, nil
	}

	const goroutines = 64
	results := make(chan *DeviceFingerprint, goroutines)
	var workers sync.WaitGroup
	workers.Add(goroutines)
	for range goroutines {
		go func() {
			defer workers.Done()
			fp, err := cache.get(generate)
			if err != nil {
				t.Errorf("cache.get: %v", err)
			}
			results <- fp
		}()
	}
	workers.Wait()
	close(results)

	var expectedHash string
	var first *DeviceFingerprint
	for fp := range results {
		if first == nil {
			first = fp
			expectedHash = fp.Hash()
		}
		if fp.Hash() != expectedHash {
			t.Fatalf("fingerprint hash = %q, want %q", fp.Hash(), expectedHash)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("generator calls = %d, want 1", got)
	}

	first.Platform = "mutated"
	again, err := cache.get(generate)
	if err != nil {
		t.Fatalf("cache.get: %v", err)
	}
	if again.Platform != "test" {
		t.Fatalf("cached platform = %q after caller mutation, want test", again.Platform)
	}
}

// A failed probe must surface as an error, never as a stand-in identity, and
// must not stick: the next call retries and caches the real fingerprint.
func TestFingerprintCacheDoesNotKeepAFailure(t *testing.T) {
	t.Parallel()

	var cache fingerprintCache
	probeErr := errors.New("probe timed out")
	fail := true
	generate := func() (DeviceFingerprint, error) {
		if fail {
			return DeviceFingerprint{}, probeErr
		}
		return DeviceFingerprint{machineID: "machine", Platform: "test"}, nil
	}

	fp, err := cache.get(generate)
	if !errors.Is(err, probeErr) || fp != nil {
		t.Fatalf("cache.get = %v, %v; want nil, %v", fp, err, probeErr)
	}

	fail = false
	fp, err = cache.get(generate)
	if err != nil {
		t.Fatalf("cache.get after recovery: %v", err)
	}
	if fp.machineID != "machine" {
		t.Fatalf("machineID = %q, want machine", fp.machineID)
	}

	fail = true
	if _, err := cache.get(generate); err != nil {
		t.Fatalf("cache.get after a cached success re-probed: %v", err)
	}
}

// Linux identity is the machine ID alone; anything that is not one is an
// error, never a stand-in, so the activation cannot silently re-key.
func TestReadMachineID(t *testing.T) {
	t.Parallel()

	const id = "0123456789abcdef0123456789abcdef"
	tests := []struct {
		name    string
		content *string
		want    string
		wantErr bool
	}{
		{name: "systemd file", content: new(id + "\n"), want: id},
		{name: "missing file", wantErr: true},
		{name: "empty file", content: new(""), wantErr: true},
		{name: "first boot placeholder", content: new("uninitialized\n"), wantErr: true},
		{name: "uppercase digits", content: new(strings.ToUpper(id)), wantErr: true},
		{name: "all zeros", content: new(strings.Repeat("0", 32)), wantErr: true},
		{name: "short id", content: new(id[:31]), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "machine-id")
			if tt.content != nil {
				if err := os.WriteFile(path, []byte(*tt.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := readMachineID(path)
			if (err != nil) != tt.wantErr {
				t.Fatalf("readMachineID() error = %v, wantErr %v", err, tt.wantErr)
			}
			if refused, ok := errors.AsType[*RejectError](err); err != nil && (!ok || refused.Reason != ReasonNoMachineID ||
				!strings.Contains(refused.Message, path) || !strings.Contains(err.Error(), refused.Hint())) {
				t.Errorf("the error lacks its reason, the file or the fix: %v", err)
			}
			if got != tt.want {
				t.Fatalf("readMachineID() = %q, want %q", got, tt.want)
			}
		})
	}
}

// A folder stands in for a file without read permission, which root would read.
func TestAMachineIDThatCannotBeRead(t *testing.T) {
	t.Parallel()
	path := t.TempDir()
	_, err := readMachineID(path)
	refused, ok := errors.AsType[*RejectError](err)
	if !ok || refused.Reason != ReasonMachineIDUnreadable || !strings.Contains(err.Error(), refused.Hint()) {
		t.Errorf("readMachineID(a folder) = %v", err)
	}
}

func TestAMachineGUIDMustBeOne(t *testing.T) {
	t.Parallel()
	const id = "0123abcd-4567-89ab-cdef-0123456789ab"
	if got, err := checkMachineGUID(id); got != strings.ToUpper(id) || err != nil {
		t.Errorf("checkMachineGUID(%q) = %q, %v", id, got, err)
	}
	for _, wrong := range []string{"", "nonsense", id[:35], "00000000-0000-0000-0000-000000000000", "{" + id + "}"} {
		_, err := checkMachineGUID(wrong)
		refused, ok := errors.AsType[*RejectError](err)
		if !ok || refused.Reason != ReasonNoMachineGUID || !strings.Contains(err.Error(), refused.Hint()) {
			t.Errorf("checkMachineGUID(%q) = %v", wrong, err)
		}
	}
}

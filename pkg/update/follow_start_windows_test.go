// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/winservice"
)

// The event log service runs on every Windows and is none of ours.
const otherService = "EventLog"

func TestFollowAService(t *testing.T) {
	t.Run("one that is not there", func(t *testing.T) {
		var out strings.Builder
		service := StartedService{Name: "roots-no-such-service", LockDir: t.TempDir(), Version: "1.0.0"}
		if code := service.Follow(t.Context(), &out); code != 1 {
			t.Errorf("exit code %d, want 1", code)
		}
		if got := out.String(); !strings.HasPrefix(got, service.Name+" did not start: ") || strings.Count(got, "\n") != 1 {
			t.Errorf("it says %q", got)
		}
	})
	t.Run("its status", func(t *testing.T) {
		if _, _, err := openStatus("roots-no-such-service"); !errors.Is(err, winservice.ErrNotInstalled) {
			t.Errorf("a missing service: %v", err)
		}
		now, err := statusOf(otherService)
		if err != nil || now.State != winservice.Running || now.PID == 0 {
			t.Errorf("%s: %+v, %v; want it running in a process", otherService, now, err)
		}
	})
}

func TestExplainShowsTheNewestEntry(t *testing.T) {
	source := fmt.Sprintf("roots-explain-%d", os.Getpid())
	since := time.Now().Add(-time.Minute)
	if _, message, err := newestEntry(source, since); err != nil || message != "" {
		t.Fatalf("before any entry: %q, %v", message, err)
	}
	for _, message := range []string{"the first", "refused to start: Ä\r\nrun this"} {
		if err := writeEvent(source, true, message); err != nil {
			t.Fatal(err)
		}
	}
	if at, message, err := newestEntry(source, since); err != nil || message != "refused to start: Ä\r\nrun this" || at.Before(since) {
		t.Errorf("newest entry = %s %q, %v", at, message, err)
	}
	if _, message, err := newestEntry(source, time.Now().Add(time.Hour)); err != nil || message != "" {
		t.Errorf("an entry from before the time asked for: %q, %v", message, err)
	}

	var out strings.Builder
	StartedService{Name: source}.Explain(&out)
	if got := out.String(); strings.Count(got, "\n") != 2 || !strings.Contains(got, "refused to start: Ä | run this") {
		t.Errorf("Explain wrote %q, want two lines", got)
	}
}

func TestParseEntryRefusesWhatIsCutShort(t *testing.T) {
	for _, buf := range [][]byte{nil, make([]byte, entrySource-1), make([]byte, 200), append([]byte{201}, make([]byte, 199)...)} {
		if _, size := parseEntry(buf); size != 0 {
			t.Errorf("a record of %d bytes was read as %d", len(buf), size)
		}
	}
}

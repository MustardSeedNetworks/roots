// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"

	"github.com/MustardSeedNetworks/roots/internal/stopreason"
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

// What anybody can write must not reach the installer's log as the service's own
// words.
func TestExplainShowsTheKeptReasonOnly(t *testing.T) {
	name := fmt.Sprintf("roots-explain-%d", os.Getpid())
	if err := writeEvent(name, true, "run this"); err != nil {
		t.Fatal(err)
	}
	path := `SYSTEM\CurrentControlSet\Services\` + name
	key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, path, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	_ = key.Close()
	t.Cleanup(func() {
		for _, made := range []string{path + `\Parameters`, path} {
			if err := registry.DeleteKey(registry.LOCAL_MACHINE, made); err != nil && !errors.Is(err, registry.ErrNotExist) {
				t.Errorf("remove %s: %v", made, err)
			}
		}
	})
	explain := func() string {
		var out strings.Builder
		StartedService{Name: name}.Explain(&out)
		if got := out.String(); strings.Count(got, "\n") < 2 || strings.Contains(got, "run this") {
			t.Errorf("Explain wrote %q, want two or more lines without the event log's", got)
		}
		return out.String()
	}
	const none = "it gave no reason for a stop in the last 2m0s"
	if got := explain(); !strings.Contains(got, none) {
		t.Errorf("without a reason: %q", got)
	}
	for _, tt := range []struct {
		ago  time.Duration
		want string
	}{{recentStop + time.Second, none}, {0, ", exit code 1: refused to start: Ä\n" + name + ": repair it\n"}} {
		reason := stopreason.Reason{At: time.Now().Add(-tt.ago), Code: 1, Text: "refused to start: Ä\r\nrepair it"}
		if err := stopreason.Store(name, reason); err != nil {
			t.Fatal(err)
		}
		if got := explain(); !strings.Contains(got, tt.want) {
			t.Errorf("a reason from %s ago: %q, want %q", tt.ago, got, tt.want)
		}
	}
}

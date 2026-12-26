// SPDX-License-Identifier: BUSL-1.1

package stopwatch_test

import (
	"io"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/stopwatch"
)

// An exchange with this computer is among the shortest times anyone measures. With
// a clock that is too coarse, most of these are zero and the others all the same.
func TestExchangesWithThisComputerTakeTime(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = io.Copy(conn, conn)
	}()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	const exchanges = 500
	times := make([]time.Duration, 0, exchanges)
	buffer := []byte{0}
	for range exchanges {
		watch := stopwatch.Start()
		if _, err = conn.Write(buffer); err != nil {
			t.Fatal(err)
		}
		if _, err = io.ReadFull(conn, buffer); err != nil {
			t.Fatal(err)
		}
		times = append(times, watch.Elapsed())
	}
	slices.Sort(times)
	different := len(slices.Compact(slices.Clone(times)))
	t.Logf("%d different times from %v to %v, median %v", different, times[0], times[exchanges-1], times[exchanges/2])
	if times[0] <= 0 {
		t.Errorf("the shortest time is %v", times[0])
	}
	if different < 20 {
		t.Errorf("only %d different times", different)
	}
}

func TestElapsedAgreesWithGosClock(t *testing.T) {
	started, watch := time.Now(), stopwatch.Start()
	time.Sleep(300 * time.Millisecond)
	elapsed, want := watch.Elapsed(), time.Since(started)
	if diff := (elapsed - want).Abs(); diff > 100*time.Millisecond {
		t.Errorf("%v, and %v by Go's clock", elapsed, want)
	}
}

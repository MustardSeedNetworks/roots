// SPDX-License-Identifier: BUSL-1.1

package httpserver_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

// startSlow serves a handler that tells the test it has the request, then
// holds it until release closes.
func startSlow(t *testing.T) (serving *httpserver.Serving, addr string, inHandler, release chan struct{}) {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	inHandler = make(chan struct{})
	release = make(chan struct{})
	srv := &http.Server{
		ReadHeaderTimeout: time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			close(inHandler)
			<-release
			_, _ = io.WriteString(w, "done")
		}),
	}
	return httpserver.Serve(srv, ln), ln.Addr().String(), inHandler, release
}

func getAsync(t *testing.T, addr string) <-chan error {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_, err = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
		}
		result <- err
	}()
	return result
}

func TestDrainLetsAnInFlightRequestFinish(t *testing.T) {
	serving, addr, inHandler, release := startSlow(t)
	reply := getAsync(t, addr)
	<-inHandler

	drained := make(chan error, 1)
	go func() { drained <- serving.Drain(context.Background()) }()

	select {
	case err := <-drained:
		t.Fatalf("Drain returned %v while a request was in flight", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)

	if err := <-reply; err != nil {
		t.Fatalf("in-flight request failed: %v", err)
	}
	if err := <-drained; err != nil {
		t.Fatalf("Drain = %v, want nil", err)
	}
	if err := <-serving.Err(); err != nil {
		t.Fatalf("Err after Drain = %v, want nil", err)
	}
}

func TestDrainClosesWhatOutlivesTheGrace(t *testing.T) {
	serving, addr, inHandler, release := startSlow(t)
	defer close(release)
	reply := getAsync(t, addr)
	<-inHandler

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := serving.Drain(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Drain = %v, want context.DeadlineExceeded", err)
	}
	if err := <-reply; err == nil {
		t.Fatal("the held request got a reply; Drain should have closed its connection")
	}
}

func TestErrReportsAListenerThatFails(t *testing.T) {
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serving := httpserver.Serve(&http.Server{ReadHeaderTimeout: time.Second}, ln)
	_ = ln.Close()

	select {
	case err := <-serving.Err():
		if err == nil {
			t.Fatal("Err = nil for a listener closed under Serve")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Err never reported the closed listener")
	}
	if err := serving.Drain(context.Background()); err != nil {
		t.Fatalf("Drain after Err was read = %v, want nil", err)
	}
}

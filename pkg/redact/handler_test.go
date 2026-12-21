// SPDX-License-Identifier: BUSL-1.1

package redact_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/redact"
)

func jsonLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(redact.NewHandler(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
}

func decode(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	var record map[string]any
	if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
		t.Fatalf("decode %q: %v", buf.String(), err)
	}
	return record
}

// secretValuer renders a secret only when the handler resolves it.
type secretValuer struct{}

func (secretValuer) LogValue() slog.Value { return slog.StringValue("password=lazy-secret") }

func TestHandlerRedactsEveryValueKind(t *testing.T) {
	var buf bytes.Buffer
	jsonLogger(&buf).Info("login failed password=secret123",
		"username", "john",
		"password", "mysecretpass",
		"session_id", "s-123",
		"token", "bearer abc123",
		"header", "Bearer abc123token",
		"err", errors.New("authentication failed: password=secret456"),
		"nilErr", error(nil),
		"headers", http.Header{"Authorization": {"Bearer t0k"}, "Accept": {"*/*"}},
		"fields", map[string]any{"api_key": "k1", "user": "alice"},
		"labels", map[string]string{"secret": "k2", "note": "pin=9999"},
		"lazy", secretValuer{},
		slog.Group("auth_data", "user", "alice", "token", "secret-token"),
		slog.Group("request", "user", "alice", "pass", slog.String("password", "nested-secret")),
		"tokenCount", 3,
		"tokenPresent", true,
		"count", 42,
	)
	out := buf.String()
	for _, leak := range []string{
		"secret123", "mysecretpass", "s-123", "abc123", "secret456", "t0k", "k1", "k2", "9999",
		"lazy-secret", "secret-token", "nested-secret",
	} {
		if strings.Contains(out, leak) {
			t.Errorf("record leaks %q: %s", leak, out)
		}
	}

	record := decode(t, &buf)
	want := map[string]any{
		"msg":          "login failed password=[REDACTED]",
		"username":     "john",
		"password":     redact.Placeholder,
		"header":       "Bearer [REDACTED]",
		"err":          "authentication failed: password=[REDACTED]",
		"lazy":         "password=[REDACTED]",
		"auth_data":    redact.Placeholder,
		"tokenCount":   redact.Placeholder,
		"tokenPresent": true,
		"count":        float64(42),
	}
	for k, v := range want {
		if record[k] != v {
			t.Errorf("%s = %#v, want %#v", k, record[k], v)
		}
	}
	if headers := record["headers"].(map[string]any); headers["Accept"] != "*/*" {
		t.Errorf("headers = %v, want Accept kept", headers)
	}
	if fields := record["fields"].(map[string]any); fields["user"] != "alice" {
		t.Errorf("fields = %v, want user kept", fields)
	}
	if request := record["request"].(map[string]any); request["user"] != "alice" {
		t.Errorf("request = %v, want user kept", request)
	}
}

func TestHandlerRedactsWithAttrsAndKeepsGroups(t *testing.T) {
	var buf bytes.Buffer
	logger := jsonLogger(&buf).With("api_key", "with-secret", "component", "server").
		WithGroup("req").With("auth", "with-auth")
	logger.Info("done", "path", "/x", "cookie", "c=1")

	out := buf.String()
	for _, leak := range []string{"with-secret", "with-auth", "c=1"} {
		if strings.Contains(out, leak) {
			t.Errorf("record leaks %q: %s", leak, out)
		}
	}
	record := decode(t, &buf)
	if record["component"] != "server" {
		t.Errorf("component = %v", record["component"])
	}
	if req := record["req"].(map[string]any); req["path"] != "/x" {
		t.Errorf("req = %v, want path under the group", req)
	}
}

// A record the handler passes on is redacted once more harmlessly: a cause
// scrubbed before logging comes out the same.
func TestHandlerIsIdempotentOnScrubbedText(t *testing.T) {
	var buf bytes.Buffer
	scrubbed := redact.Cause("agent refused password hunter2 with Bearer abc")
	jsonLogger(&buf).Error(scrubbed, "cause", scrubbed)
	record := decode(t, &buf)
	if record["msg"] != scrubbed || record["cause"] != scrubbed {
		t.Errorf("handler changed scrubbed text %q: %v", scrubbed, record)
	}
}

func TestHandlerEnabledFollowsTheInnerHandler(t *testing.T) {
	h := redact.NewHandler(slog.NewTextHandler(&bytes.Buffer{}, &slog.HandlerOptions{Level: slog.LevelWarn}))
	if h.Enabled(context.Background(), slog.LevelInfo) || !h.Enabled(context.Background(), slog.LevelError) {
		t.Error("Enabled does not follow the inner handler's level")
	}
}

func TestAttrKeepsScalarValues(t *testing.T) {
	now := time.Now()
	for _, a := range []slog.Attr{
		slog.Int("count", 42), slog.Int64("size", 1024), slog.Float64("rate", 3.14),
		slog.Bool("enabled", true), slog.Duration("elapsed", time.Second), slog.Time("timestamp", now),
	} {
		if got := redact.Attr(a); !got.Equal(a) {
			t.Errorf("Attr(%v) = %v, want it unchanged", a, got)
		}
	}
}

func TestHandlerIsSafeForConcurrentUse(t *testing.T) {
	var (
		mu  sync.Mutex
		buf bytes.Buffer
	)
	logger := slog.New(redact.NewHandler(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return buf.Write(p)
	}), nil)))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { logger.Info("x", "password", "concurrent-secret") })
	}
	wg.Wait()
	if strings.Contains(buf.String(), "concurrent-secret") {
		t.Errorf("leak under concurrency: %s", buf.String())
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

type account struct {
	Name     string
	Password string
	Nested   struct{ APIKey string }
}

type named struct{ v string }

func (n named) String() string { return "secret=" + n.v }

func TestHandlerFailsClosedOnOtherValues(t *testing.T) {
	const removed = "removed-value"
	var buf bytes.Buffer
	acct := account{Name: "bob", Password: removed}
	acct.Nested.APIKey = removed
	link, err := url.Parse("https://admin:" + removed + "@host/x")
	if err != nil {
		t.Fatal(err)
	}
	jsonLogger(&buf).Info("values",
		"account", acct,
		"accountPtr", &acct,
		"stringer", named{removed},
		"query", url.Values{"token": {removed}, "q": {"find me"}},
		"multi", map[string][]string{"x": {"password=" + removed}},
		"link", link,
		"raw", []byte("secret="+removed),
		"nums", []int{1, 2},
		"fn", make(chan int),
		"pin", 1234,
	)
	// The pin is checked on its decoded field below: a substring scan for
	// its digits also matches the record's nanosecond timestamp.
	if out := buf.String(); strings.Contains(out, removed) {
		t.Errorf("record leaks %q: %s", removed, out)
	}
	record := decode(t, &buf)
	if acctOut := record["account"].(map[string]any); acctOut["Name"] != "bob" {
		t.Errorf("account = %v, want Name kept", acctOut)
	}
	if record["fn"] != redact.Placeholder {
		t.Errorf("fn = %v, want an unrenderable value replaced", record["fn"])
	}
	if record["pin"] != redact.Placeholder {
		t.Errorf("pin = %v, want a number under a sensitive key replaced", record["pin"])
	}
	if q := record["query"].(map[string]any); q["q"] == nil {
		t.Errorf("query = %v, want q kept", q)
	}
	if nums := record["nums"].([]any); len(nums) != 2 {
		t.Errorf("nums = %v", nums)
	}
}

func TestHandlerRedactsEverythingUnderASensitiveGroup(t *testing.T) {
	var buf bytes.Buffer
	logger := jsonLogger(&buf).WithGroup("credentials").With("user", "bob-with")
	logger.Info("x", "user", "bob-direct", "count", 987654)
	out := buf.String()
	for _, leak := range []string{"bob-with", "bob-direct", "987654"} {
		if strings.Contains(out, leak) {
			t.Errorf("sensitive group leaks %q: %s", leak, out)
		}
	}
}

type rawBytes []byte

type label string

func TestValueRendersBytesAndNamedStrings(t *testing.T) {
	const removed = "removed-value"
	tests := []struct {
		name string
		in   any
		want any
	}{
		{"byte slice", []byte("secret=" + removed), "secret=[REDACTED]"},
		{"byte array", [12]byte{'t', 'o', 'k', 'e', 'n', '=', 'a', 'b', 'c', 'd', 'e', 'f'}, "token=[REDACTED]"},
		{"named byte slice", rawBytes("password=" + removed), "password=[REDACTED]"},
		{"named string", label("password=" + removed), "password=[REDACTED]"},
		{"raw json", json.RawMessage(`{"password":"` + removed + `","n":1}`), map[string]any{"password": redact.Placeholder, "n": float64(1)}},
		{"invalid raw json", json.RawMessage("token=" + removed), "token=[REDACTED]"},
		{"ints", []int{1, 2}, []int{1, 2}},
	}
	for _, tt := range tests {
		got := redact.Value(tt.in)
		if fmt.Sprint(got) != fmt.Sprint(tt.want) {
			t.Errorf("%s: Value(%v) = %v, want %v", tt.name, tt.in, got, tt.want)
		}
	}
}

type nilErr struct{}

func (*nilErr) Error() string { panic("nil receiver") }

type nilStringer struct{ s string }

func (n *nilStringer) String() string { return n.s }

type badJSON struct{ A int }

func (badJSON) MarshalJSON() ([]byte, error) { panic("marshal") }

func TestValueNeverPanics(t *testing.T) {
	var buf bytes.Buffer
	logger := jsonLogger(&buf)
	logger.Info("x",
		"typedNilErr", (*nilErr)(nil),
		"nilStringer", (*nilStringer)(nil),
		"badJSON", badJSON{A: 1},
		"panicErr", &nilErr{},
	)
	record := decode(t, &buf)
	if record["typedNilErr"] != nil || record["nilStringer"] != nil {
		t.Errorf("typed nils = %v, %v; want null", record["typedNilErr"], record["nilStringer"])
	}
	if record["badJSON"] != redact.Placeholder || record["panicErr"] != redact.Placeholder {
		t.Errorf("panicking values = %v, %v; want the placeholder", record["badJSON"], record["panicErr"])
	}
}

func TestValueKeepsLargeIntegersInStructs(t *testing.T) {
	type sample struct {
		Big  int64
		Card int64
	}
	got := redact.Value(sample{Big: 9007199254740993, Card: 4111111111111111})
	m := got.(map[string]any)
	if fmt.Sprint(m["Big"]) != "9007199254740993" {
		t.Errorf("Big = %v, want the exact integer past 2^53", m["Big"])
	}
	if m["Card"] != redact.Placeholder {
		t.Errorf("Card = %v, want a card number replaced", m["Card"])
	}
}

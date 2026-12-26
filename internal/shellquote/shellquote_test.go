package shellquote

import "testing"

func TestQuote(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"":                        "''",
		"/usr/local/bin/trellisd": "/usr/local/bin/trellisd",
		"/Users/op/Library/Application Support/Trellis/certs/server.crt": "'/Users/op/Library/Application Support/Trellis/certs/server.crt'",
		"/tmp/it's": `'/tmp/it'\''s'`,
	}
	for in, want := range tests {
		if got := Quote(in); got != want {
			t.Errorf("Quote(%q) = %q, want %q", in, got, want)
		}
	}
}

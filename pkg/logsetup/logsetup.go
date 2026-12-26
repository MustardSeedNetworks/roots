// SPDX-License-Identifier: BUSL-1.1

// Package logsetup builds a product's base slog handler: text or JSON, at the
// operator's level, wrapped in [redact.Handler] so nothing reaches the sink
// unredacted.
//
// It returns a handler and never installs one. The product decides where the
// handler goes, what tees (stream, SSE, audit) it adds inside the redactor
// (see [Encoder]), and whether to call slog.SetDefault; wrapping
// slog.Default() here would loop through the standard log package's own
// bridge to slog.
//
// [Tail] keeps the last lines in memory for a support bundle.
// [RotatingFile] opens an owner-only log file that rotates; the rotation
// bounds, field renames and environment variable names stay in the product.
package logsetup

import (
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/MustardSeedNetworks/roots/pkg/redact"
)

// Format is how records are encoded.
type Format int

const (
	// Text is slog's key=value encoding.
	Text Format = iota
	// JSON is one JSON object per record.
	JSON
)

// ParseFormat reads "text" or "json", in any case. Empty is [Text].
func ParseFormat(s string) (Format, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "text":
		return Text, nil
	case "json":
		return JSON, nil
	default:
		return Text, fmt.Errorf("log format %q is not text or json", s)
	}
}

// ParseLevel reads debug, info, warn (or warning) or error, in any case, with
// slog's +N/-N offsets. Empty is info.
func ParseLevel(s string) (slog.Level, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return slog.LevelInfo, nil
	}
	if strings.EqualFold(s, "warning") {
		s = "warn"
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(s)); err != nil {
		return slog.LevelInfo, fmt.Errorf("log level %q is not debug, info, warn or error", s)
	}
	return level, nil
}

// NewHandler returns a redacting handler that encodes records to w in format.
// opts may be nil.
func NewHandler(w io.Writer, format Format, opts *slog.HandlerOptions) *redact.Handler {
	return redact.NewHandler(Encoder(w, format, opts))
}

// Encoder returns the bare text or JSON handler for w, for a product that
// tees records (a UI stream, SSE) before encoding them: it wraps the encoder
// in its tee and the tee in [redact.NewHandler], so the tee sees only
// redacted records.
func Encoder(w io.Writer, format Format, opts *slog.HandlerOptions) slog.Handler {
	if format == JSON {
		return slog.NewJSONHandler(w, opts)
	}
	return slog.NewTextHandler(w, opts)
}

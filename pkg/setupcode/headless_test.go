// SPDX-License-Identifier: BUSL-1.1

package setupcode

import (
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf16"

	"github.com/MustardSeedNetworks/roots/pkg/password"
	"github.com/MustardSeedNetworks/roots/pkg/passwordpolicy"
)

func TestGeneratePassword(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for range 100 {
		pw, err := GeneratePassword()
		if err != nil {
			t.Fatal(err)
		}
		if len(pw) != 24 {
			t.Fatalf("password %q has length %d, want 24", pw, len(pw))
		}
		if seen[pw] {
			t.Fatalf("password %q generated twice", pw)
		}
		seen[pw] = true
	}
}

func utf16Text(order binary.AppendByteOrder, s string) string {
	var out []byte
	for _, unit := range utf16.Encode([]rune(s)) {
		out = order.AppendUint16(out, unit)
	}
	return string(out)
}

func TestReadPassword(t *testing.T) {
	t.Parallel()
	maxPW := strings.Repeat("a", password.MaxBytes)
	tests := []struct {
		name string
		in   string
		want string
		err  error
	}{
		{"line feed", "correct horse\n", "correct horse", nil},
		{"crlf", "correct horse\r\n", "correct horse", nil},
		{"no line ending", "correct horse", "correct horse", nil},
		{"only first line", "first\nsecond\n", "first", nil},
		{"spaces are kept", "  padded  \n", "  padded  ", nil},
		{"carriage return inside is kept", "a\rb\n", "a\rb", nil},
		{"maximum length", maxPW + "\n", maxPW, nil},
		{"maximum length crlf", maxPW + "\r\n", maxPW, nil},
		{"one byte too long", maxPW + "x\n", "", ErrPasswordTooLong},
		{"too long without newline", maxPW + "xxxxxx", "", ErrPasswordTooLong},
		{"empty", "", "", ErrEmptyPassword},
		{"blank line", "\n", "", ErrEmptyPassword},
		{"blank crlf line", "\r\n", "", ErrEmptyPassword},
		{"UTF-8", "contraseña für alle\r\n", "contraseña für alle", nil},
		{"UTF-8 with a mark", "\xef\xbb\xbfcontraseña\r\n", "contraseña", nil},
		{"maximum length with a mark", "\xef\xbb\xbf" + maxPW + "\r\n", maxPW, nil},
		{"only a mark", "\xef\xbb\xbf\r\n", "", ErrEmptyPassword},
		{"UTF-16 LE with a mark", "\xff\xfe" + utf16Text(binary.LittleEndian, "correct horse\r\n"), "", ErrPasswordNotText},
		{"UTF-16 BE with a mark", "\xfe\xff" + utf16Text(binary.BigEndian, "correct horse\r\n"), "", ErrPasswordNotText},
		{"UTF-16 LE", utf16Text(binary.LittleEndian, "correct horse\r\n"), "", ErrPasswordNotText},
		{"UTF-16 BE", utf16Text(binary.BigEndian, "correct horse\r\n"), "", ErrPasswordNotText},
		{"Latin-1", "contrase\xf1a\r\n", "", ErrPasswordNotText},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ReadPassword(strings.NewReader(tc.in))
			if !errors.Is(err, tc.err) {
				t.Fatalf("error = %v, want %v", err, tc.err)
			}
			if got != tc.want {
				t.Fatalf("password = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReadPasswordReadError(t *testing.T) {
	t.Parallel()
	boom := errors.New("closed pipe")
	if _, err := ReadPassword(iotest.ErrReader(boom)); !errors.Is(err, boom) {
		t.Fatalf("error = %v, want the reader's error", err)
	}
}

func TestReadPasswordDoesNotReadUnbounded(t *testing.T) {
	t.Parallel()
	r := &countingReader{}
	if _, err := ReadPassword(r); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("error = %v, want ErrPasswordTooLong", err)
	}
	if r.n > 4*password.MaxBytes {
		t.Fatalf("read %d bytes from an endless stream", r.n)
	}
}

type countingReader struct{ n int }

func (c *countingReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	c.n += len(p)
	return len(p), nil
}

func TestGeneratedPasswordsPassThePolicy(t *testing.T) {
	t.Parallel()
	for range 200 {
		pw, err := GeneratePassword()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := passwordpolicy.Check(t.Context(), pw, passwordpolicy.Context{}); err != nil {
			t.Fatalf("generated password %q rejected: %v", pw, err)
		}
	}
}

// SPDX-License-Identifier: BUSL-1.1

package setupcode

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/MustardSeedNetworks/roots/pkg/password"
)

// generatedBytes of entropy encode to a 24-character password.
const generatedBytes = 18

// utf8Mark is what some Windows editors put in front of UTF-8 text.
const utf8Mark = "\ufeff"

var (
	// ErrEmptyPassword means standard input held no password.
	ErrEmptyPassword = errors.New("setupcode: no password was supplied")

	// ErrPasswordTooLong means the first line is longer than password.MaxBytes.
	ErrPasswordTooLong = errors.New("setupcode: password is too long")

	// ErrPasswordNotText means the first line is not plain UTF-8. Windows
	// PowerShell writes UTF-16 with `>` and Out-File, and nobody could type the
	// password that would come of it.
	ErrPasswordNotText = errors.New(
		"setupcode: the password file is not plain UTF-8 text; save it as UTF-8")
)

// GeneratePassword returns a random 24-character password (144 bits, URL-safe
// base64) for `<product> setup --generate-password`. The product prints it once
// and stores only its hash; it passes the policy in pkg/passwordpolicy.
func GeneratePassword() (string, error) {
	raw := make([]byte, generatedBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("setupcode: generate password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// ReadPassword returns the first line of r with its line ending removed, for
// `<product> setup --password-stdin`. Nothing else is trimmed: spaces belong to
// the password. A UTF-8 mark in front is dropped, and any other encoding is
// refused. It reads at most password.MaxBytes plus the mark and a line ending,
// so a stream without a newline cannot grow memory.
func ReadPassword(r io.Reader) (string, error) {
	br := bufio.NewReaderSize(r, len(utf8Mark)+password.MaxBytes+2)
	line, err := br.ReadSlice('\n')
	switch {
	case errors.Is(err, bufio.ErrBufferFull):
		return "", ErrPasswordTooLong
	case err != nil && !errors.Is(err, io.EOF):
		return "", fmt.Errorf("setupcode: read password: %w", err)
	}
	pw := strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r")
	pw = strings.TrimPrefix(pw, utf8Mark)
	switch {
	case !utf8.ValidString(pw) || strings.ContainsRune(pw, 0):
		return "", ErrPasswordNotText
	case pw == "":
		return "", ErrEmptyPassword
	case len(pw) > password.MaxBytes:
		return "", ErrPasswordTooLong
	}
	return pw, nil
}

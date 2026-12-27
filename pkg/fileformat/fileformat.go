// SPDX-License-Identifier: BUSL-1.1

// Package fileformat numbers the JSON files a product stores, so that a release
// refuses a file it would misread and leaves it as it is.
//
// A file names its format and, where an older release can still read it, the oldest
// format whose release can. That matters when an update is undone or rolled back:
// some files are not put back, because they are kept on purpose, lie outside the
// data directory or belong to the updater. The older release then meets them as the
// newer one wrote them. From v1.0.0 on such a file therefore only gains fields, and
// no field changes its meaning.
//
// The older release drops the fields it does not know when it saves the file. A
// field whose loss would make something less safe (access, an approval, a limit, a
// switched-off feature that would come on again) must not be added that way: it goes
// into a file of its own, which the older release does not touch, or into a database
// that carries it over.
//
// A key without any structure, such as raw key bytes, has no number: its form is the
// format, and another form gets another file name.
//
// [Private] is a file in a directory that has to be checked each time.
//
// [Format.WriteFile] and [SetAside] look at the directory first and change it after
// that, so the caller has to be the only one who writes the file: it holds the
// product's instance lock, or a lock of the file's own.
//
// A file that was set aside is the product's data like the original, with the same
// secrets in it, and the product never removes it. Undoing an update or rolling it back
// moves it with the original to the data that was replaced, which the updater keeps until
// it next replaces data.
package fileformat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"regexp"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/regularfile"
	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
)

var (
	// ErrNewer reports a file that a later version of the product wrote and this
	// one cannot read.
	ErrNewer = errors.New("written by a later version")
	// ErrUnreadable reports a file whose number or contents cannot be read. A file
	// without a number is one of them.
	ErrUnreadable = errors.New("cannot be read")
)

// UnreadMark is in the name of every file that was set aside, before the time.
const UnreadMark = ".unread-"

// setAside is what [freeName] adds to a name.
var setAside = regexp.MustCompile(`\.unread-\d{8}T\d{6}Z(-\d+)?$`)

// Original is the name of the file that name was set aside from, and name itself if it was
// not. It takes one ending off: nothing sets such a file aside again.
func Original(name string) string {
	if at := setAside.FindStringIndex(name); at != nil {
		return name[:at[0]]
	}
	return name
}

const (
	defaultField      = "format"
	readableFromField = "readable_from"
)

// Format is how this release writes one kind of file.
type Format struct {
	// Product is the name in the messages: "Seed".
	Product string
	// Field is the name of the number in the file. Empty means "format".
	Field string
	// Number is the format this release writes, from 1.
	Number int
	// ReadableFrom is the oldest format whose release can still read what this one
	// writes. Zero means only Number.
	//
	// Such a release ignores the fields it does not know, and loses them when it
	// saves the file. Name an older format only where that loss does no harm; see
	// the package's description.
	ReadableFrom int
	// Reads is the oldest format this release reads itself, without a conversion. Zero
	// means only Number. A format that names ReadableFrom needs it as well: the older
	// release writes its own format again, which this one meets after the next update.
	Reads int
	// FirstUnnumbered is a kind of file that was in use before it had a number: a file
	// without one is of format 1. A later format has one, like any other.
	FirstUnnumbered bool
}

// Decode reads raw into v. The numbers come first: a file that this release must not
// read is told apart from a damaged one before anything else is looked at. Unknown
// fields are refused in a file of this format or an earlier one, and ignored in one of
// a later format that this release can still read. The error is [ErrNewer] or [ErrUnreadable].
// A Format that no release can have gives an error of its own, which says nothing
// about the file.
//
// After an error v may hold a part of the file. Do not go on with it: decode into a
// fresh value, not over the settings in use or the defaults.
func (f Format) Decode(raw []byte, v any) error {
	fields, number, err := f.header(raw)
	if err != nil {
		return err
	}
	delete(fields, f.field())
	delete(fields, readableFromField)
	body, err := json.Marshal(fields)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if number <= f.Number {
		dec.DisallowUnknownFields()
	}
	if err = dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	return nil
}

// header reads the numbers of raw and returns them with all of its fields.
func (f Format) header(raw []byte) (map[string]json.RawMessage, int, error) {
	if err := f.valid(); err != nil {
		return nil, 0, err
	}
	var fields map[string]json.RawMessage
	err := json.Unmarshal(raw, &fields)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	if fields == nil {
		return nil, 0, fmt.Errorf("%w: it is empty", ErrUnreadable)
	}
	number := 1
	if _, ok := fields[f.field()]; ok || !f.FirstUnnumbered {
		if number, err = positive(fields, f.field()); err != nil {
			return nil, 0, err
		}
	}
	from := number
	if _, ok := fields[readableFromField]; ok {
		if from, err = positive(fields, readableFromField); err != nil {
			return nil, 0, err
		}
	}
	switch {
	case from > number:
		return nil, 0, fmt.Errorf("%w: %s is higher than %s", ErrUnreadable, readableFromField, f.field())
	case from > f.Number:
		return nil, 0, fmt.Errorf("%w of %s, nothing was changed (format %d, this version reads up to %d)",
			ErrNewer, f.Product, number, f.Number)
	case number < f.oldest():
		return nil, 0, fmt.Errorf("%w: format %d, this version reads from %d", ErrUnreadable, number, f.oldest())
	}
	return fields, number, nil
}

func positive(fields map[string]json.RawMessage, name string) (int, error) {
	raw, ok := fields[name]
	if !ok {
		return 0, fmt.Errorf("%w: it has no %s", ErrUnreadable, name)
	}
	var number int
	if err := json.Unmarshal(raw, &number); err != nil || number < 1 {
		return 0, fmt.Errorf("%w: %s is not a number from 1", ErrUnreadable, name)
	}
	return number, nil
}

// Encode writes v, which must be a JSON object without fields of the numbers' names,
// with the numbers in front.
func (f Format) Encode(v any) ([]byte, error) {
	if err := f.valid(); err != nil {
		return nil, err
	}
	body, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("fileformat: %w", err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(body, &fields); err != nil || fields == nil {
		return nil, fmt.Errorf("fileformat: %T is not written as an object", v)
	}
	for _, name := range []string{f.field(), readableFromField} {
		if _, ok := fields[name]; ok {
			return nil, fmt.Errorf("fileformat: %T has a field %q of its own", v, name)
		}
	}
	if !f.FirstUnnumbered || f.Number > 1 {
		head := fmt.Sprintf(`{%q:%d`, f.field(), f.Number)
		if f.ReadableFrom != 0 && f.ReadableFrom != f.Number {
			head += fmt.Sprintf(`,%q:%d`, readableFromField, f.ReadableFrom)
		}
		if len(fields) > 0 {
			head += ","
		}
		body = append([]byte(head), body[1:]...)
	}
	var out bytes.Buffer
	if err = json.Indent(&out, body, "", "  "); err != nil {
		return nil, fmt.Errorf("fileformat: %w", err)
	}
	return append(out.Bytes(), '\n'), nil
}

// ReadFile reads the file name in root into v. A missing one is [fs.ErrNotExist].
func (f Format) ReadFile(root *os.Root, name string, v any) error {
	raw, err := root.ReadFile(name)
	if err != nil {
		return err
	}
	if err = f.Decode(raw, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// WriteFile replaces the file name in root with v. It does not replace one that
// [Format.Decode] would refuse to read into v's type: [SetAside] moves that out of the
// way, and only when somebody asked for it.
func (f Format) WriteFile(root *os.Root, name string, v any, perm os.FileMode) error {
	data, err := f.Encode(v)
	if err != nil {
		return err
	}
	old, err := root.ReadFile(name)
	if err == nil {
		err = f.Decode(old, reflect.New(reflect.TypeOf(v)).Interface())
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s: %w", name, err)
	}
	return atomicfile.WriteFileIn(root, name, data, perm)
}

// SetAside renames the file name in root to a free name beside it, which it returns.
func SetAside(root *os.Root, name string) (string, error) {
	aside, err := freeName(root, name)
	if err != nil {
		return "", err
	}
	return aside, atomicfile.Rename(root, name, aside)
}

// maxCopy is far above any file with a format.
const maxCopy = 1 << 20

// KeepBeside copies the file name in root to a free name beside it, which it returns.
// It is for a file whose absence means something, a default for example: the caller then
// replaces the first name in one step, and there always is a file. write saves the copy the
// way the caller saves the file itself, with the same owner and access: a product refuses to
// start on data that its service cannot open. A file of more than 1 MB is not copied.
//
// It is no hard link: a product also refuses data in which a file has two names, as it
// would after a power cut before the first name is replaced.
func KeepBeside(root *os.Root, name string, write func(aside string, data []byte) error) (string, error) {
	return keepBeside(root, name, maxCopy, write)
}

func keepBeside(root *os.Root, name string, limit int64, write func(string, []byte) error) (string, error) {
	aside, err := freeName(root, name)
	if err != nil {
		return "", err
	}
	data, err := regularfile.Read(root, name, limit)
	if err != nil {
		return "", err
	}
	return aside, write(aside, data)
}

func freeName(root *os.Root, name string) (string, error) {
	stamped := name + UnreadMark + time.Now().UTC().Format("20060102T150405Z")
	aside := stamped
	for n := 2; ; n++ {
		_, err := root.Lstat(aside)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return "", err
		}
		aside = fmt.Sprintf("%s-%d", stamped, n)
	}
	return aside, nil
}

// valid refuses a Format that no release can have. That is a mistake in the program
// and says nothing about a file.
func (f Format) valid() error {
	switch {
	case f.Number < 1 || f.ReadableFrom < 0 || f.ReadableFrom > f.Number:
		return fmt.Errorf("fileformat: format %d readable from %d is not possible", f.Number, f.ReadableFrom)
	case f.Reads < 0 || f.Reads > f.Number:
		return fmt.Errorf("fileformat: a release that reads from %d cannot read its own format %d", f.Reads, f.Number)
	case f.ReadableFrom != 0 && f.ReadableFrom < f.oldest():
		return fmt.Errorf("fileformat: a release of format %d could read this, but not the other way round", f.ReadableFrom)
	}
	return nil
}

func (f Format) oldest() int {
	if f.Reads != 0 {
		return f.Reads
	}
	return f.Number
}

func (f Format) field() string {
	if f.Field != "" {
		return f.Field
	}
	return defaultField
}

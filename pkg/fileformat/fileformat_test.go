// SPDX-License-Identifier: BUSL-1.1

package fileformat_test

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/fileformat"
)

type settings struct {
	Name string `json:"name,omitempty"`
}

type laterSettings struct {
	Name  string `json:"name,omitempty"`
	Color string `json:"color,omitempty"`
}

var second = fileformat.Format{Product: "Widget", Number: 2}

func TestDecode(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		raw  string
		want string
		err  error
	}{
		"own format":                      {`{"format":2,"name":"a"}`, "a", nil},
		"own format, readable by older":   {`{"format":2,"readable_from":1,"name":"a"}`, "a", nil},
		"own format, unknown field":       {`{"format":2,"name":"a","color":"red"}`, "", fileformat.ErrUnreadable},
		"later, still readable":           {`{"format":5,"readable_from":2,"name":"a","color":"red"}`, "a", nil},
		"later, readable, damaged":        {`{"format":5,"readable_from":2,"name":7}`, "", fileformat.ErrUnreadable},
		"later":                           {`{"format":3,"name":"a"}`, "", fileformat.ErrNewer},
		"later, contents this one cannot": {`{"format":3,"name":{"first":"a"}}`, "", fileformat.ErrNewer},
		"later, readable from later":      {`{"format":5,"readable_from":3,"name":"a"}`, "", fileformat.ErrNewer},
		"earlier":                         {`{"format":1,"name":"a"}`, "", fileformat.ErrUnreadable},
		"no number":                       {`{"name":"a"}`, "", fileformat.ErrUnreadable},
		"number in another case":          {`{"Format":2,"name":"a"}`, "", fileformat.ErrUnreadable},
		"zero":                            {`{"format":0}`, "", fileformat.ErrUnreadable},
		"a text for a number":             {`{"format":"2"}`, "", fileformat.ErrUnreadable},
		"null for a number":               {`{"format":null}`, "", fileformat.ErrUnreadable},
		"readable from more than it is":   {`{"format":2,"readable_from":3}`, "", fileformat.ErrUnreadable},
		"readable from nothing":           {`{"format":3,"readable_from":0}`, "", fileformat.ErrUnreadable},
		"cut short":                       {`{"format":3,"name":"a`, "", fileformat.ErrUnreadable},
		"more after it":                   {`{"format":2}{}`, "", fileformat.ErrUnreadable},
		"empty":                           {``, "", fileformat.ErrUnreadable},
		"null":                            {`null`, "", fileformat.ErrUnreadable},
		"list":                            {`[]`, "", fileformat.ErrUnreadable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var got settings
			err := second.Decode([]byte(tc.raw), &got)
			if !errors.Is(err, tc.err) || tc.err == nil && got.Name != tc.want {
				t.Errorf("Decode = %q, %v; want %q, %v", got.Name, err, tc.want, tc.err)
			}
			if errors.Is(err, fileformat.ErrNewer) && !strings.Contains(err.Error(), "written by a later version of Widget, nothing was changed") {
				t.Errorf("the message is %q", err)
			}
		})
	}
}

// A kind of file from before the numbers keeps its first form.
func TestAFirstFormatWithoutANumber(t *testing.T) {
	t.Parallel()
	first := fileformat.Format{Product: "Widget", Number: 1, FirstUnnumbered: true}
	next := fileformat.Format{Product: "Widget", Number: 2, ReadableFrom: 1, Reads: 1, FirstUnnumbered: true}
	for name, tc := range map[string]struct {
		format fileformat.Format
		raw    string
		err    error
	}{
		"its own":                     {first, `{"name":"a"}`, nil},
		"unknown field":               {first, `{"name":"a","color":"red"}`, fileformat.ErrUnreadable},
		"later, still readable":       {first, `{"format":2,"readable_from":1,"name":"a","color":"red"}`, nil},
		"later":                       {first, `{"format":2,"name":"a"}`, fileformat.ErrNewer},
		"later, readable from later":  {first, `{"format":3,"readable_from":2,"name":"a"}`, fileformat.ErrNewer},
		"later, without its number":   {first, `{"readable_from":2,"name":"a"}`, fileformat.ErrUnreadable},
		"number in another case":      {first, `{"Format":2,"name":"a"}`, fileformat.ErrUnreadable},
		"null for a number":           {first, `{"format":null,"name":"a"}`, fileformat.ErrUnreadable},
		"null":                        {first, `null`, fileformat.ErrUnreadable},
		"empty":                       {first, ``, fileformat.ErrUnreadable},
		"the next release reads it":   {next, `{"name":"a"}`, nil},
		"and one that no longer does": {fileformat.Format{Product: "Widget", Number: 2, FirstUnnumbered: true}, `{"name":"a"}`, fileformat.ErrUnreadable},
	} {
		var got settings
		if err := tc.format.Decode([]byte(tc.raw), &got); !errors.Is(err, tc.err) || err == nil && got.Name != "a" {
			t.Errorf("%s: Decode = %q, %v; want %v", name, got.Name, err, tc.err)
		}
	}
}

// The program's own mistake must not look like a file of a later version.
func TestAnImpossibleFormatSaysNothingAboutTheFile(t *testing.T) {
	t.Parallel()
	for _, format := range []fileformat.Format{{}, {Number: 1, Reads: 2}, {Number: 2, ReadableFrom: 1}} {
		err := format.Decode([]byte(`{"format":1}`), &settings{})
		if err == nil || errors.Is(err, fileformat.ErrNewer) || errors.Is(err, fileformat.ErrUnreadable) {
			t.Errorf("Decode with %+v = %v", format, err)
		}
	}
}

func TestEncode(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		format fileformat.Format
		value  any
		want   string
	}{
		"plain":              {fileformat.Format{Number: 2}, settings{"a"}, `{"format":2,"name":"a"}`},
		"no contents":        {fileformat.Format{Number: 2}, settings{}, `{"format":2}`},
		"same number":        {fileformat.Format{Number: 2, ReadableFrom: 2}, settings{"a"}, `{"format":2,"name":"a"}`},
		"readable by older":  {fileformat.Format{Number: 2, ReadableFrom: 1, Reads: 1}, settings{"a"}, `{"format":2,"readable_from":1,"name":"a"}`},
		"another name":       {fileformat.Format{Number: 2, Field: "version"}, settings{"a"}, `{"version":2,"name":"a"}`},
		"first, unnumbered":  {fileformat.Format{Number: 1, FirstUnnumbered: true}, settings{"a"}, `{"name":"a"}`},
		"second after that":  {fileformat.Format{Number: 2, FirstUnnumbered: true}, settings{"a"}, `{"format":2,"name":"a"}`},
		"no number":          {fileformat.Format{}, settings{"a"}, ""},
		"readable by later":  {fileformat.Format{Number: 1, ReadableFrom: 2}, settings{"a"}, ""},
		"not read back":      {fileformat.Format{Number: 2, ReadableFrom: 1}, settings{"a"}, ""},
		"reads only later":   {fileformat.Format{Number: 1, Reads: 2}, settings{"a"}, ""},
		"reads from below 0": {fileformat.Format{Number: 1, Reads: -1}, settings{"a"}, ""},
		"a list":             {fileformat.Format{Number: 1}, []string{"a"}, ""},
		"nothing":            {fileformat.Format{Number: 1}, nil, ""},
		"its own number":     {fileformat.Format{Number: 1}, map[string]int{"format": 7}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			raw, err := tc.format.Encode(tc.value)
			if (err != nil) != (tc.want == "") {
				t.Fatalf("Encode: %v", err)
			}
			if got := strings.Join(strings.Fields(string(raw)), ""); got != tc.want {
				t.Errorf("Encode = %s, want %s", got, tc.want)
			}
		})
	}
}

// Going back leaves some files as the newer release wrote them. The older one reads
// them, saves them, and the newer one, back again, reads that.
func TestAnOlderReleaseSavesAFileItCanStillRead(t *testing.T) {
	t.Parallel()
	root := openDir(t)
	older := fileformat.Format{Product: "Widget", Number: 1}
	newer := fileformat.Format{Product: "Widget", Number: 2, ReadableFrom: 1, Reads: 1}
	if err := newer.WriteFile(root, "a.json", laterSettings{Name: "a", Color: "red"}, 0o600); err != nil {
		t.Fatal(err)
	}
	var old settings
	if err := older.ReadFile(root, "a.json", &old); err != nil || old.Name != "a" {
		t.Fatalf("the older release read %q, %v", old.Name, err)
	}
	old.Name = "b"
	if err := older.WriteFile(root, "a.json", old, 0o600); err != nil {
		t.Fatal(err)
	}
	var again settings
	if err := older.ReadFile(root, "a.json", &again); err != nil || again.Name != "b" {
		t.Errorf("the older release read %q, %v after its own save", again.Name, err)
	}
	var back laterSettings
	if err := newer.ReadFile(root, "a.json", &back); err != nil || back != (laterSettings{Name: "b"}) {
		t.Errorf("the newer release read %+v, %v after the next update", back, err)
	}
	if raw := read(t, root, "a.json"); strings.Contains(raw, "red") || strings.Contains(raw, "readable_from") {
		t.Errorf("the older release cannot keep what it does not know, but wrote %s", raw)
	}
}

// Between keeping the old file and writing the new one there always is a file.
func TestKeepBesideLeavesTheFile(t *testing.T) {
	t.Parallel()
	root := openDir(t)
	if err := root.WriteFile("a.json", []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	aside, err := fileformat.KeepBeside(root, "a.json", func(aside string, data []byte) error {
		return atomicfile.WriteFileIn(root, aside, data, 0o600)
	})
	if err != nil || read(t, root, "a.json") != "damaged" {
		t.Fatalf("KeepBeside = %q, %v; the file is %q", aside, err, read(t, root, "a.json"))
	}
	first, err := root.Lstat("a.json")
	if err != nil {
		t.Fatal(err)
	}
	if second, statErr := root.Lstat(aside); statErr != nil || os.SameFile(first, second) {
		t.Errorf("%s is a second name of the file, %v: no product starts on that", aside, statErr)
	}
	if err = atomicfile.WriteFileIn(root, "a.json", []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := read(t, root, aside); got != "damaged" || !strings.HasPrefix(aside, "a.json"+fileformat.UnreadMark) {
		t.Errorf("%s = %q", aside, got)
	}
}

func TestARefusedFileIsNotReplaced(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		raw string
		err error
	}{
		"later":                       {`{"format":3,"name":"kept"}`, fileformat.ErrNewer},
		"own format, unknown field":   {`{"format":2,"name":"kept","color":"red"}`, fileformat.ErrUnreadable},
		"own format, wrong type":      {`{"format":2,"name":7}`, fileformat.ErrUnreadable},
		"later, readable, wrong type": {`{"format":5,"readable_from":2,"name":7}`, fileformat.ErrUnreadable},
		"no number":                   {`{"name":"kept"}`, fileformat.ErrUnreadable},
		"damaged":                     {`{"format":2,"na`, fileformat.ErrUnreadable},
		"empty":                       {``, fileformat.ErrUnreadable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := openDir(t)
			if err := root.WriteFile("a.json", []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			err := second.WriteFile(root, "a.json", settings{"new"}, 0o600)
			if !errors.Is(err, tc.err) || !strings.Contains(err.Error(), "a.json") {
				t.Errorf("WriteFile = %v, want %v and the file's name", err, tc.err)
			}
			if got := read(t, root, "a.json"); got != tc.raw {
				t.Errorf("the file is now %q", got)
			}
			// Somebody asked for a new one: the old one stays under another name.
			var names []string
			for range 2 {
				aside, err := fileformat.SetAside(root, "a.json")
				if err != nil {
					t.Fatal(err)
				}
				names = append(names, aside)
				if err = second.WriteFile(root, "a.json", settings{"new"}, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if names[0] == names[1] || read(t, root, names[0]) != tc.raw {
				t.Errorf("the old file was not kept in %q", names)
			}
		})
	}
}

func TestReadFileOfNoFile(t *testing.T) {
	t.Parallel()
	if err := second.ReadFile(openDir(t), "a.json", &settings{}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadFile = %v", err)
	}
}

func openDir(t *testing.T) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func read(t *testing.T, root *os.Root, name string) string {
	t.Helper()
	raw, err := root.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestOriginalOfAFileThatWasSetAside(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for range 3 { // the later ones get a number, if they are set aside in the same second
		if err = root.WriteFile("a.json", []byte("damaged"), 0o600); err != nil {
			t.Fatal(err)
		}
		aside, asideErr := fileformat.SetAside(root, "a.json")
		if asideErr != nil || aside == "a.json" || fileformat.Original(aside) != "a.json" {
			t.Errorf("Original(%q) = %q, %v", aside, fileformat.Original(aside), asideErr)
		}
	}
	for _, other := range []string{
		"a.json", "a.json.unread-", "a.json.unread-mine", "a.json.unread-20261227T080000Z.old", "a.json.unread-20261227", "a.json-20261227T080000Z",
	} {
		if got := fileformat.Original(other); got != other {
			t.Errorf("Original(%q) = %q", other, got)
		}
	}
}

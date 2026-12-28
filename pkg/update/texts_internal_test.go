// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	gobuild "go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/callout"
	"github.com/MustardSeedNetworks/roots/pkg/fileformat"
	"github.com/MustardSeedNetworks/roots/pkg/release"
)

// inDetail are the sentinels without a code. They answer a command or a request and end no
// attempt, or they are rare, and the page then shows their message as the detail.
var inDetail = []string{
	"ErrAction", "ErrCannotTell", "ErrCheckOff", "ErrDataInUse", "ErrMode", "ErrNotPrivileged", "ErrRequestFile",
	"ErrRequestKept", "ErrRequestWaiting", "ErrRollbackTarget", "ErrRunLockHeld", "ErrStateMixed", "ErrTrigger",
	"ErrUnfinished", "errNoStarterName", "errNotOnRecord", "errNotRunLock", "errNotServing", "errNothingSaved",
	"errNothingToRepairWith", "errOtherFolder", "errRunningNow", "errRunningUnknown", "errUndoBegun", "errUnmarked",
}

// source is the package's code without its tests.
func source(t *testing.T) []*ast.File {
	t.Helper()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	return files
}

// A new sentinel either gets a code or is put on the list above.
func TestEverySentinelHasACodeOrIsListed(t *testing.T) {
	var covered []string
	declared := map[string]bool{}
	for _, file := range source(t) {
		ast.Inspect(file, func(node ast.Node) bool {
			if _, ok := node.(*ast.FuncDecl); ok {
				return false
			}
			spec, ok := node.(*ast.ValueSpec)
			if !ok {
				return true
			}
			if spec.Names[0].Name == "known" {
				for _, entry := range spec.Values[0].(*ast.CompositeLit).Elts {
					if name, isName := entry.(*ast.CompositeLit).Elts[0].(*ast.Ident); isName {
						covered = append(covered, name.Name)
					}
				}
			}
			for _, name := range spec.Names {
				if regexp.MustCompile(`^(E|e)rr[A-Z]`).MatchString(name.Name) {
					declared[name.Name] = true
				}
			}
			return true
		})
	}
	for name := range declared {
		if slices.Contains(covered, name) == slices.Contains(inDetail, name) {
			t.Errorf("%s: want it either in known, with its code, or in inDetail", name)
		}
	}
	for _, name := range inDetail {
		if !declared[name] {
			t.Errorf("%s is listed and does not exist", name)
		}
	}
}

func TestTextCodesAreAllOfThem(t *testing.T) {
	var declared []string
	for _, file := range source(t) {
		ast.Inspect(file, func(node ast.Node) bool {
			spec, ok := node.(*ast.ValueSpec)
			if !ok || !regexp.MustCompile(`^text[A-Z]`).MatchString(spec.Names[0].Name) {
				return true
			}
			code, err := strconv.Unquote(spec.Values[0].(*ast.BasicLit).Value)
			if err != nil {
				t.Fatal(err)
			}
			declared = append(declared, code)
			return true
		})
	}
	codes := TextCodes()
	slices.Sort(declared)
	slices.Sort(codes)
	if len(declared) == 0 || !slices.Equal(declared, codes) {
		t.Errorf("TextCodes = %q, declared are %q", codes, declared)
	}
}

// The page fills its sentences by these names, and its test reads the ones behind the codes.
func TestTextsHaveTheNamesBehindTheirCode(t *testing.T) {
	raw, err := os.ReadFile("texts.go")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, line := range regexp.MustCompile(`(?m)^\t(text\w+) += "\w+" +//(.*)$`).FindAllStringSubmatch(string(raw), -1) {
		names[line[1]] = line[2]
	}
	used := 0
	for _, file := range source(t) {
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			code, isName := call.Args[len(call.Args)-2].(*ast.Ident)
			values, isLiteral := call.Args[len(call.Args)-1].(*ast.CompositeLit)
			if !isName || !isLiteral || !strings.HasPrefix(code.Name, "text") {
				return true
			}
			for _, element := range values.Elts {
				used++
				name, unquoteErr := strconv.Unquote(element.(*ast.KeyValueExpr).Key.(*ast.BasicLit).Value)
				if unquoteErr != nil || !regexp.MustCompile(`\b`+name+`\b`).MatchString(names[code.Name]) {
					t.Errorf("%s has the value %q, and behind it stands %q", code.Name, name, names[code.Name])
				}
			}
			return true
		})
	}
	if used < 15 {
		t.Errorf("found only %d values", used)
	}
}

// A value of another kind would be left out of its sentence, and nobody would see it here.
func TestTextsHaveOnlyValuesThatAreKept(t *testing.T) {
	files := token.NewFileSet()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var parsed []*ast.File
	for _, name := range names {
		if fits, matchErr := gobuild.Default.MatchFile(".", name); matchErr != nil || !fits || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(files, name, nil, 0)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		parsed = append(parsed, file)
	}
	found := types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
	listed, err := exec.CommandContext(t.Context(), "go", "list", "-export", "-deps", "-f", "{{.ImportPath}}\t{{.Export}}", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	compiled := map[string]string{}
	for line := range strings.Lines(string(listed)) {
		path, file, _ := strings.Cut(strings.TrimSpace(line), "\t")
		compiled[path] = file
	}
	checker := types.Config{Importer: importer.ForCompiler(files, "gc", func(path string) (io.ReadCloser, error) {
		return os.Open(compiled[path])
	})}
	if _, err = checker.Check("update", files, parsed, &found); err != nil {
		t.Fatal(err)
	}
	const values = "github.com/MustardSeedNetworks/roots/pkg/apierr.Values"
	kinds := map[string]int{}
	see := func(value ast.Expr) {
		kind := types.Default(found.Types[value].Type).String()
		if kinds[kind]++; !slices.Contains([]string{"string", "int", "uint64"}, kind) {
			t.Errorf("%s: a %s is left out", files.Position(value.Pos()), kind)
		}
	}
	for _, file := range parsed {
		ast.Inspect(file, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.CompositeLit:
				if found.Types[node].Type.String() == values {
					for _, element := range node.Elts {
						see(element.(*ast.KeyValueExpr).Value)
					}
				}
			case *ast.AssignStmt:
				for i, target := range node.Lhs {
					index, ok := target.(*ast.IndexExpr)
					if ok && len(node.Rhs) == len(node.Lhs) && found.Types[index.X].Type.String() == values {
						see(node.Rhs[i])
					}
				}
			}
			return true
		})
	}
	if kinds["string"] < 15 || kinds["int"] < 3 || kinds["uint64"] < 3 {
		t.Errorf("found only %v", kinds)
	}
}

func codesOf(texts []apierr.Text) string {
	codes := make([]string, 0, len(texts))
	for _, text := range texts {
		codes = append(codes, text.Code)
	}
	return strings.Join(codes, " ")
}

var errForeign = errors.New("rpm: scriptlet failed")

func TestStatusSaysByCodeWhyItFailed(t *testing.T) {
	inUse := &inUseError{product: Product{Name: "widget"}, pid: 4711, outcome: dataStays}
	room := &NoRoomError{Place: "/var/lib", Need: 300 << 20, Free: 100 << 20}
	for name, tt := range map[string]struct {
		err    error
		codes  string
		detail string
	}{
		"nothing known": {errForeign, "", errForeign.Error()},
		"words around the system's": {
			fmt.Errorf("record the update: %w", errForeign), "", "record the update: rpm: scriptlet failed",
		},
		"the package": {
			fmt.Errorf("%w: update to 2 failed and 1 was restored: %w", ErrRolledBack,
				says(fmt.Errorf("install: %w", errForeign), textPackage, nil)),
			"package", errForeign.Error(),
		},
		"another copy": {fmt.Errorf("%w; try", inUse), "in_use", ""},
		"no room":      {&undoneError{error: &attemptError{error: room, to: "2"}, cause: CauseNoRoom}, "no_room", ""},
		"a rollback while an update runs": {
			refusedError{why: "an update is running", cause: ErrUpdateRunning}, "update_running ask_again", "",
		},
		"disabled": {disabledError("widget.service", "systemctl enable widget.service"), "disabled", ""},
		"not genuine": {
			notFetched(fmt.Errorf("verify x: %w: %w", release.ErrVerification, errForeign)), "not_verified", errForeign.Error(),
		},
		"no connection":     {notFetched(fmt.Errorf("find it: %w", errForeign)), "source", errForeign.Error()},
		"older data":        {olderDataError{to: "2", from: "1", where: keptCopy{folder: "/x", served: true}}, "older_data data_kept saved_since", ""},
		"and no copy":       {olderDataError{to: "2", from: "1"}, "older_data data_lost", ""},
		"a release by hand": {newerInstalled(fmt.Errorf("cut; %w: 3", ErrSuperseded), "3"), "cut_short newer_installed", ""},
		"neither came up":   {errors.Join(notRunning("2", fmt.Errorf("ask: %w", errForeign)), notRunning("1", fmt.Errorf("ask: %w", errForeign))), "not_running not_running", "rpm: scriptlet failed\nrpm: scriptlet failed"},
		"a cause beside a failed start": {
			errors.Join(fmt.Errorf("%w: %w", ErrRolledBack, inUse), says(fmt.Errorf("start: %w", errForeign), textNotStarted, nil)),
			"in_use not_started", errForeign.Error(),
		},
		"the same twice": {errors.Join(errNotStarted, errNotStarted), "not_started", ""},
		"a package that is gone": {(&noPackageError{
			version: "1", kept: notUsable("1", fs.ErrNotExist), reason: errForeign,
		}).cannotUndo("2", false), "cut_short kept_gone not_whole install_by_hand data_back_if", errForeign.Error()},
		"data of two versions": {(&noPackageError{
			version: "1", kept: notUsable("1", release.ErrVerification), reason: errForeign,
		}).cannotUndo("2", true), "cut_short kept_damaged not_whole install_by_hand data_back",
			release.ErrVerification.Error() + "\n" + errForeign.Error()},
		"an installation without a record": {(&noPackageError{
			version: "1", kept: notUsable("1", fs.ErrNotExist), reason: errUntold, untold: true,
		}).cannotUndo("2", true), "cut_short kept_gone not_whole install_by_hand", ""},
		"packages change before it": {fmt.Errorf("%w: %w", errNotBegun,
			says(fmt.Errorf("%w: a program", errPackagesBusy), textPackagesBusy, nil)), "not_begun packages_busy", ""},
		"Windows Installer before it": {fmt.Errorf("%w: %w", errNotBegun,
			fmt.Errorf("install: %w: %w", errInstallerAtWork, errForeign)), "not_begun packages_busy", errForeign.Error()},
		"a kept package of another folder": {refusedError{why: errOtherFolder.Error() + ". Put it back", cause: errOtherFolder}, "",
			ErrRollbackRefused.Error() + ": " + errOtherFolder.Error() + ". Put it back"},
		"a service Windows may start": {errors.Join(errMayStart, fmt.Errorf("%w: %w", ErrRolledBack, inUse)), "may_start in_use", ""},
		"packages changed for a day":  {errPackagesTooLong, "packages_too_long", ""},
		"half of it unknown":          {errors.Join(ErrNoRollbackPoint, errForeign), "no_way_back", errForeign.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			st := StatusFor(time.Now(), "1", "", tt.err)
			if got := codesOf(st.Texts); got != tt.codes || st.Detail != tt.detail || st.Error != tt.err.Error() {
				t.Errorf("texts %q, detail %q, error %q; want %q, %q", got, st.Detail, st.Error, tt.codes, tt.detail)
			}
		})
	}
	if got := room.text().Values; !reflect.DeepEqual(got,
		apierr.Values{"place": "/var/lib", "need": uint64(300), "free": uint64(100), "more": uint64(200)}) {
		t.Errorf("no_room has %v", got)
	}
}

// Whatever fails, a page without the English message still has something to show. Every
// sentinel is tried by itself and in each kind of wrapping.
func TestNoFailureIsWithoutCodeAndDetail(t *testing.T) {
	leaves := map[string]error{
		"foreign": errForeign, "system": &fs.PathError{Op: "open", Path: "/x", Err: syscall.EACCES},
		"no package": ErrUnsupportedInstall, "folder": ErrServiceDir, "disabled": disabledError("x", "y"),
		"update cut": errUpdateCutShort, "rollback cut": errCutShort, "wait": errPackagesWait, "earlier": errEarlierUndone,
		"left stopped": errLeftStopped, "record": errRecordLost, "answered": errAnsweredSince, "start": errNotStarted,
		"mixed": ErrStateMixed, "data in use": ErrDataInUse, "starter": &StarterError{Name: "widget-update.path"},
	}
	wraps := map[string]func(error) error{
		"bare":      func(err error) error { return err },
		"wrapped":   func(err error) error { return fmt.Errorf("do it: %w", err) },
		"joined":    func(err error) error { return errors.Join(err, nil) },
		"undone":    func(err error) error { return errors.Join(ErrRolledBack, &undoneError{error: err}) },
		"attempt":   func(err error) error { return &attemptError{error: err, to: "2"} },
		"no record": func(err error) error { return leftToItselfError{err} },
	}
	for leaf, err := range leaves {
		for wrap, with := range wraps {
			st := StatusFor(time.Now(), "1", "", with(err))
			if st.Error == "" || len(st.Texts) == 0 && st.Detail == "" {
				t.Errorf("%s, %s: %+v", leaf, wrap, st)
			}
		}
	}
}

func TestStatusDetailIsShortPlainText(t *testing.T) {
	st := StatusFor(time.Now(), "1", "", errors.New("\x1b[31mred\x00\u202e line\nnext "+strings.Repeat("ä", 2*maxDetail)))
	if !strings.HasPrefix(st.Detail, "[31mred line\nnext ä") || len(st.Detail) > maxDetail {
		t.Errorf("detail of %d bytes: %q", len(st.Detail), st.Detail)
	}
	long := textOf(textDataKept, apierr.Values{"folder": strings.Repeat("x", 2*maxValue)})
	if got, has := long.Values["folder"]; has {
		t.Errorf("half a folder: %v", got)
	}
}

// The release that an update goes back to can be one that knows no texts.
func TestAReleaseWithoutTextsReadsTheStatus(t *testing.T) {
	dataDir := t.TempDir()
	want := StatusFor(time.Now().Truncate(time.Second), "1", "", fmt.Errorf("%w: %w", ErrRolledBack, notRunning("2", fmt.Errorf("ask: %w", errForeign))))
	if err := SaveStatus(dataDir, want); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, StatusName))
	if err != nil {
		t.Fatal(err)
	}
	var before struct {
		At      time.Time `json:"at"`
		Outcome Outcome   `json:"outcome"`
		From    string    `json:"from"`
		To      string    `json:"to"`
		Error   string    `json:"error"`
		Cause   Cause     `json:"cause"`
		Process int       `json:"process"`
		NextTry time.Time `json:"nextTry"`
	}
	first := fileformat.Format{Product: "the updater", Number: 1, FirstUnnumbered: true}
	if err = first.Decode(raw, &before); err != nil || before.Outcome != want.Outcome || before.Error != want.Error {
		t.Errorf("read %+v, %v; want %+v", before, err, want)
	}
	got, _, err := LoadStatus(dataDir)
	if err != nil || codesOf(got.Texts) != "not_running" || got.Detail != want.Detail {
		t.Errorf("LoadStatus = %+v, %v; want %+v", got, err, want)
	}
	// Without texts the file stays in the first form, which releases before that read too.
	if err = SaveStatus(dataDir, Status{Outcome: OutcomeInstalled}); err != nil {
		t.Fatal(err)
	}
	if raw, err = os.ReadFile(filepath.Join(dataDir, StatusName)); err != nil || strings.Contains(string(raw), "format") {
		t.Errorf("saved %s, %v", raw, err)
	}
}

// What is too long to be read again leaves out the texts, and never the outcome.
func TestAStatusThatIsTooLongLeavesOutItsTexts(t *testing.T) {
	dataDir := t.TempDir()
	st := Status{Outcome: OutcomeFailed, Error: "why"}
	for range 40 {
		st.Texts = append(st.Texts, textOf(textDataKept, apierr.Values{"folder": strings.Repeat("x", maxValue)}))
	}
	if err := SaveStatus(dataDir, st); err != nil {
		t.Fatal(err)
	}
	if got, _, err := LoadStatus(dataDir); err != nil || got.Error != "why" || got.Texts != nil {
		t.Errorf("LoadStatus = %+v, %v", got, err)
	}
}

func TestLeftoverIsTheOnlyTextThatGoesAndComes(t *testing.T) {
	reason := says(errors.New(leftoverNote+"\nbad json\nmove it"), textLeftover, apierr.Values{"folder": "/x"})
	own := StatusFor(time.Now(), "1", "", errors.Join(notRunning("2", fmt.Errorf("ask: %w", errForeign)), ErrNoRollbackPoint))
	with := own.withLeftover(reason).withLeftover(reason)
	if got := codesOf(with.Texts); got != "not_running no_way_back leftover" || with.Detail != own.Detail {
		t.Errorf("with the leftover: %q, %q", got, with.Detail)
	}
	if gone := with.withLeftover(nil); !reflect.DeepEqual(gone, own) {
		t.Errorf("once it is gone: %+v, want %+v", gone, own)
	}
	lost := StatusFor(time.Now(), "1", "", errRecordLost).withLeftover(reason)
	if got := codesOf(lost.Texts); got != "record_lost leftover" {
		t.Errorf("a lost record: %q", got)
	}
	if gone := lost.withLeftover(nil); !reflect.DeepEqual(gone, Status{}) {
		t.Errorf("a lost record that somebody has seen to: %+v", gone)
	}
	lost.Outcome = OutcomeRolledBack // which stays on record
	if gone := lost.withLeftover(nil); gone.Error != "" || gone.Texts != nil || gone.Detail != "" {
		t.Errorf("a lost record of an attempt that stays: %+v", gone)
	}
}

// A part without a code has no sentence, so the page has to show the message, which has all.
func TestLeftoverBesideAFailureWithoutACode(t *testing.T) {
	reason := says(errors.New(leftoverNote+" bad json"), textLeftover, apierr.Values{"folder": "/x"})
	old := Status{Outcome: OutcomeFailed, Error: "why an older release failed"}
	if st := old.withLeftover(reason); st.Texts != nil || !strings.Contains(st.Error, old.Error+"\n"+leftoverNote) {
		t.Errorf("an older release's failure: %+v", st)
	}
	own := StatusFor(time.Now(), "1", "", notRunning("2", fmt.Errorf("ask: %w", errForeign)))
	if own.Detail == "" {
		t.Fatal("no detail to leave out")
	}
	noted := errors.New(leftoverNote + " of an older release")
	st := own.withLeftover(&sayingError{error: noted})
	if st.Texts != nil || st.Detail != "" || !strings.Contains(st.Error, noted.Error()) {
		t.Errorf("an older release's leftover: %+v", st)
	}
}

// More than the updater can write to the data directory.
func TestTextsOfAFileAreLimited(t *testing.T) {
	dir := t.TempDir()
	st := Status{Outcome: OutcomeFailed, Error: "why", Detail: "a\x1bb", Texts: []apierr.Text{{
		Code: textLeftover, Values: apierr.Values{
			"folder": "/x\x1b", "more": map[string]any{"a": 1}, "long": strings.Repeat("x", maxValue+1), "copies": 2,
		},
	}}}
	load := func() Status {
		t.Helper()
		if err := SaveStatus(dir, st); err != nil {
			t.Fatal(err)
		}
		read, _, err := LoadStatus(dir)
		if err != nil {
			t.Fatal(err)
		}
		return read
	}
	read := load()
	want := apierr.Values{"folder": "/x", "copies": 2.0}
	if len(read.Texts) != 1 || !reflect.DeepEqual(read.Texts[0].Values, want) || read.Detail != "ab" {
		t.Errorf("read %+v", read)
	}
	if left := read.leftoverTexts(); len(left) != 1 || !reflect.DeepEqual(left[0].Values, apierr.Values{"folder": "/x"}) {
		t.Errorf("leftover %+v", left)
	}
	st.Texts[0].Values = apierr.Values{"folder": strings.Repeat("x", maxValue+1)}
	if left := load().leftoverTexts(); len(left) != 1 || len(left[0].Values) != 0 {
		t.Errorf("leftover without its folder %+v", left)
	}
	many := apierr.Values{}
	for i := range apierr.MaxValues + 1 {
		many[strconv.Itoa(i)] = i
	}
	longest := strings.Repeat("y", maxCode)
	st.Texts = []apierr.Text{{Code: textTriedAgain, Values: many}, {Code: longest}}
	if read = load(); codesOf(read.Texts) != textTriedAgain+" "+longest || len(read.Texts[0].Values) != 0 {
		t.Errorf("too many values: %+v", read.Texts)
	}
	st.Texts[1].Code += "y"
	if read = load(); read.Texts != nil || read.Error != "why" {
		t.Errorf("a code that is too long: %+v", read)
	}
	st.Texts = slices.Repeat([]apierr.Text{{Code: textTriedAgain}}, maxTexts+1)
	if read = load(); read.Texts != nil || read.Error != "why" {
		t.Errorf("too many texts: %+v", read)
	}
}

func TestOnlyTheSourceIsToldToBeChecked(t *testing.T) {
	for _, other := range []error{context.Canceled, callout.ErrOff, callout.ErrSetupPending, callout.ErrUnknown} {
		if texts, _ := textsFor(notFetched(fmt.Errorf("find: %w", other))); texts != nil {
			t.Errorf("%v: %+v", other, texts)
		}
	}
	for _, source := range []error{errForeign, context.DeadlineExceeded} {
		if texts, _ := textsFor(notFetched(fmt.Errorf("find: %w", source))); codesOf(texts) != textSource {
			t.Errorf("%v: %+v", source, texts)
		}
	}
}

func TestWhoMayNotInstallGetsNoDetails(t *testing.T) {
	st := StatusFor(time.Now(), "1", "", fmt.Errorf("%w: %w", ErrRolledBack, errors.Join(
		&inUseError{product: Product{Name: "widget"}, pid: 4711, outcome: dataStays}, errForeign)))
	st.NextTry = time.Now()
	short, held := st.WithoutDetails()
	want := Status{At: st.At, Outcome: st.Outcome, From: st.From, Cause: CauseInUse, NextTry: st.NextTry}
	if !held || !reflect.DeepEqual(short, want) {
		t.Errorf("WithoutDetails = %+v, %v; want %+v", short, held, want)
	}
	if _, held = (Status{Outcome: OutcomeInstalled}).WithoutDetails(); held {
		t.Error("an update that worked holds something back")
	}
	if _, held = (Status{Outcome: OutcomeFailed, Error: "why"}).WithoutDetails(); !held {
		t.Error("a message without codes is held back in silence")
	}
	checked, failed := Availability{Running: "1", Error: "why", Texts: []apierr.Text{{Code: textSource}}, Detail: "x"}.WithoutDetails()
	if !failed || !reflect.DeepEqual(checked, Availability{Running: "1"}) {
		t.Errorf("WithoutDetails = %+v, %v", checked, failed)
	}
}

func TestTextsAreSentAsTheyAreKept(t *testing.T) {
	raw, err := json.Marshal(StatusFor(time.Time{}, "1", "", says(errForeign, textDataKept, apierr.Values{"folder": "/x"})))
	if err != nil || !strings.Contains(string(raw), `"texts":[{"code":"data_kept","values":{"folder":"/x"}}]`) {
		t.Errorf("%s, %v", raw, err)
	}
}

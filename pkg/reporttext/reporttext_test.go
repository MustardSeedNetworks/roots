// SPDX-License-Identifier: BUSL-1.1

package reporttext_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/pdfdoc"
	"github.com/MustardSeedNetworks/roots/pkg/reporttext"
	"github.com/MustardSeedNetworks/roots/pkg/reporttext/reporttexttest"
)

const (
	english = `{"cover": {"title": "Report about {{name}}"}, "status": {"done": "completed"}, "ap_one": "{{count}} access point", "ap_other": "{{count}} access points"}`
	spanish = `{"cover": {"title": "Informe de {{name}}"}, "status": {"done": "completado"}, "ap_one": "{{count}} punto de acceso", "ap_other": "{{count}} puntos de acceso"}`
)

func texts(t *testing.T, in reporttext.Language, files ...string) *reporttext.Texts {
	t.Helper()
	data := make([][]byte, len(files))
	for i, file := range files {
		data[i] = []byte(file)
	}
	found, err := reporttext.New(in, data...)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestAReportIsWrittenInItsLanguage(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, time.September, 2, 7, 5, 0, 0, time.UTC)
	say := func(w *reporttext.Texts) []string {
		return []string{
			w.Say("cover.title", "name", "{{count}}"), w.Count("ap", 1), w.Count("ap", 0), w.Count("ap", 12345),
			w.Int(-1234), w.Number(12345.678, 2), w.Number(-0.25, 1), w.Percent(85.36, 1), w.Date(at), w.Moment(at),
			w.ShortDate(at), w.ShortMoment(at), w.Code("status", "done"), w.Code("status", "new code"),
		}
	}
	for _, tt := range []struct {
		language reporttext.Language
		file     string
		want     []string
	}{
		{reporttext.English, english, []string{
			"Report about {{count}}", "1 access point", "0 access points", "12,345 access points",
			"-1,234", "12,345.68", "-0.2", "85.4%", "September 2, 2026", "September 2, 2026, 07:05 UTC",
			"Sep 2, 2026", "Sep 2, 2026, 07:05 UTC", "completed", "new code",
		}},
		{reporttext.Spanish, spanish, []string{
			"Informe de {{count}}", "1 punto de acceso", "0 puntos de acceso", "12.345 puntos de acceso",
			"-1234", "12.345,68", "-0,2", "85,4\u00a0%", "2 de septiembre de 2026", "2 de septiembre de 2026, 07:05 UTC",
			"2 sept 2026", "2 sept 2026, 07:05 UTC", "completado", "new code",
		}},
	} {
		w := texts(t, tt.language, tt.file)
		if got := say(w); !slices.Equal(got, tt.want) {
			t.Errorf("%s:\n got %q\nwant %q", tt.language, got, tt.want)
		}
		if err := w.Err(); err != nil {
			t.Error(err)
		}
		if got := w.Language(); got != tt.language {
			t.Errorf("the language is %q, want %q", got, tt.language)
		}
	}
}

// A report rounds as fmt does, or the same reading ends in another digit on the
// page and in the report.
func TestNumbersRoundAsElsewhere(t *testing.T) {
	t.Parallel()
	w := texts(t, reporttext.English, english)
	for i := range 100_000 {
		value := float64(i) / 1000
		want := fmt.Sprintf("%.1f", value)
		if got := w.Number(value, 1); got != want {
			t.Fatalf("Number(%v) is %q, want %q", value, got, want)
		}
		if got := w.Percent(value, 1); got != want+"%" {
			t.Fatalf("Percent(%v) is %q, want %q", value, got, want+"%")
		}
	}
}

// A report must not be handed out with a gap in it.
func TestAMissingTextIsAnError(t *testing.T) {
	t.Parallel()
	w := texts(t, reporttext.Spanish, spanish)
	w.Say("cover.title")
	w.Say("cover.date")
	w.Say("cover.date")
	want := "the report has no text in es for name in cover.title, cover.date"
	if err := w.Err(); err == nil || err.Error() != want {
		t.Errorf("got %v, want %q", err, want)
	}
}

func TestWhatIsNotTextsIsRefused(t *testing.T) {
	t.Parallel()
	for name, files := range map[string][]string{
		"not JSON":   {"{"},
		"a number":   {`{"a": {"b": 1}}`},
		"a text two": {`{"a": {"b": "x"}}`, `{"a.b": "y"}`},
	} {
		var data [][]byte
		for _, file := range files {
			data = append(data, []byte(file))
		}
		if _, err := reporttext.New(reporttext.English, data...); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := reporttext.New("fr"); !errors.Is(err, reporttext.ErrLanguage) {
		t.Errorf("French gave %v", err)
	}
}

func TestParse(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"en", "es"} {
		if got, err := reporttext.Parse(name); err != nil || string(got) != name {
			t.Errorf("%q gave %q, %v", name, got, err)
		}
	}
	for _, name := range []string{"", "EN", "es-MX", "fr"} {
		if got, err := reporttext.Parse(name); !errors.Is(err, reporttext.ErrLanguage) {
			t.Errorf("%q gave %q, %v", name, got, err)
		}
	}
}

// The space before the Spanish percent sign must not come out as a code.
func TestAPercentageCanBePrinted(t *testing.T) {
	t.Parallel()
	pdf, err := pdfdoc.New()
	if err != nil {
		t.Fatal(err)
	}
	pdf.AddPage()
	pdf.SetFont("", 10)
	if got := pdf.Lines(texts(t, reporttext.Spanish).Percent(8, 0), 50); strings.Contains(strings.Join(got, ""), `\u`) {
		t.Errorf("printed %q", got)
	}
}

func TestSharedWords(t *testing.T) {
	t.Parallel()
	reporttexttest.SameTexts(t, []byte(english), []byte(spanish))
	got := reporttexttest.SharedWords(
		[]string{"Channel 36: 2 access points", "Status: paused, lobby"}, []string{"Canal 36: 2 Access points", "Estado: Lobby"},
	)
	if want := []string{"access", "lobby", "points"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

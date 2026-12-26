// SPDX-License-Identifier: BUSL-1.1

// Package reporttext is what a report says, in the reader's language: its
// texts, its numbers and its dates. The texts are the product's.
package reporttext

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"golang.org/x/text/number"
)

// Language is a language a report can be written in.
type Language string

// The products' two languages.
const (
	English Language = "en"
	Spanish Language = "es"
)

// ErrLanguage is a language no report can be written in.
var ErrLanguage = errors.New("a report is written in en or es")

// Parse reads a language as a request names it.
func Parse(name string) (Language, error) {
	switch Language(name) {
	case English:
		return English, nil
	case Spanish:
		return Spanish, nil
	}
	return "", ErrLanguage
}

var placeholder = regexp.MustCompile(`\{\{(\w+)\}\}`)

// Texts writes one report. A text that is missing is remembered and makes
// [Texts.Err] fail, so that no report is handed out with a gap in it, or with
// a sentence in another language. Texts is not safe for concurrent use.
type Texts struct {
	language Language
	printer  *message.Printer
	words    map[string]string
	missing  []string
}

// New reads the texts of a language from JSON files. The name of a text is the
// path to it, joined by dots.
func New(in Language, files ...[]byte) (*Texts, error) {
	tag := language.AmericanEnglish
	switch in {
	case English:
	case Spanish:
		tag = language.Spanish
	default:
		return nil, ErrLanguage
	}
	t := &Texts{language: in, printer: message.NewPrinter(tag), words: map[string]string{}}
	for _, file := range files {
		words, err := Read(file)
		if err != nil {
			return nil, fmt.Errorf("read the report texts in %s: %w", in, err)
		}
		for key, text := range words {
			if _, taken := t.words[key]; taken {
				return nil, fmt.Errorf("read the report texts in %s: %q is there twice", in, key)
			}
			t.words[key] = text
		}
	}
	return t, nil
}

// Read is the texts in a JSON file by name.
func Read(file []byte) (map[string]string, error) {
	var tree map[string]any
	if err := json.Unmarshal(file, &tree); err != nil {
		return nil, err
	}
	words := map[string]string{}
	return words, flatten(words, "", tree)
}

func flatten(words map[string]string, prefix string, tree map[string]any) error {
	for name, value := range tree {
		key := prefix + name
		switch v := value.(type) {
		case string:
			words[key] = v
		case map[string]any:
			if err := flatten(words, key+".", v); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%q is not a text", key)
		}
	}
	return nil
}

// Language is the language the texts are in.
func (t *Texts) Language() Language { return t.language }

// Err names what the report needed and has no text for.
func (t *Texts) Err() error {
	if len(t.missing) == 0 {
		return nil
	}
	return fmt.Errorf("the report has no text in %s for %s", t.language, strings.Join(t.missing, ", "))
}

func (t *Texts) lack(what string) {
	if !slices.Contains(t.missing, what) {
		t.missing = append(t.missing, what)
	}
}

// Say is the text named key, with each {{name}} replaced by the value that
// follows name in values. A value is printed as it is, whatever is in it.
func (t *Texts) Say(key string, values ...string) string {
	text, ok := t.words[key]
	if !ok {
		t.lack(key)
		return ""
	}
	return placeholder.ReplaceAllStringFunc(text, func(found string) string {
		name := found[2 : len(found)-2]
		for i := 1; i < len(values); i += 2 {
			if values[i-1] == name {
				return values[i]
			}
		}
		t.lack(name + " in " + key)
		return ""
	})
}

// Code words a stored code, such as a status: the text named code in group. A
// code with no text, which another version may have stored, is printed as it is.
func (t *Texts) Code(group, code string) string {
	if key := group + "." + code; t.words[key] != "" {
		return t.Say(key)
	}
	return code
}

// Count is the text for n things, {{count}} of them: key_one or key_other, as
// i18next names them.
func (t *Texts) Count(key string, n int, values ...string) string {
	form := "_other"
	if n == 1 {
		form = "_one"
	}
	return t.Say(key+form, slices.Concat(values, []string{"count", t.Int(n)})...)
}

// Int is a whole number.
func (t *Texts) Int(n int) string { return t.Number(float64(n), 0) }

// Number is value to so many decimals.
func (t *Texts) Number(value float64, decimals int) string {
	value = rounded(value, decimals)
	return t.printer.Sprint(number.Decimal(value, t.format(value, decimals)...))
}

// Percent is value, a number of hundredths, with the percent sign.
func (t *Texts) Percent(value float64, decimals int) string {
	const hundred = 100
	value = rounded(value, decimals)
	return t.printer.Sprint(number.Percent(value/hundred, t.format(value, decimals)...))
}

// rounded is value to so many decimals as fmt rounds it. Left to x/text, a
// report could differ in the last digit from the same number elsewhere.
func rounded(value float64, decimals int) float64 {
	r, err := strconv.ParseFloat(strconv.FormatFloat(value, 'f', decimals, 64), 64)
	if err != nil {
		return value
	}
	return r
}

func (t *Texts) format(value float64, decimals int) []number.Option {
	options := []number.Option{number.Scale(decimals)}
	// Spanish separates thousands from five digits on, which x/text ignores.
	const fiveDigits = 10000
	if t.language == Spanish && math.Abs(value) < fiveDigits {
		options = append(options, number.NoSeparator())
	}
	return options
}

// spanishMonths are the months as Spanish writes them within a date.
var spanishMonths = [...]string{
	"enero", "febrero", "marzo", "abril", "mayo", "junio",
	"julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre",
}

// Date is the day of at, written out, in the time zone at is in.
func (t *Texts) Date(at time.Time) string {
	if t.language == Spanish {
		return strconv.Itoa(at.Day()) + " de " + spanishMonths[at.Month()-1] + " de " + strconv.Itoa(at.Year())
	}
	return at.Format("January 2, 2006")
}

// Moment is at to the minute, with its zone, as [Texts.Date] writes the day.
func (t *Texts) Moment(at time.Time) string { return t.Date(at) + ", " + at.Format("15:04 MST") }

// spanishShortMonths are the months as Spanish shortens them.
var spanishShortMonths = [...]string{
	"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sept", "oct", "nov", "dic",
}

// ShortDate is the day of at as a table prints it.
func (t *Texts) ShortDate(at time.Time) string {
	if t.language == Spanish {
		return strconv.Itoa(at.Day()) + " " + spanishShortMonths[at.Month()-1] + " " + strconv.Itoa(at.Year())
	}
	return at.Format("Jan 2, 2006")
}

// ShortMoment is at to the minute, with its zone, as [Texts.ShortDate] writes
// the day.
func (t *Texts) ShortMoment(at time.Time) string {
	return t.ShortDate(at) + ", " + at.Format("15:04 MST")
}

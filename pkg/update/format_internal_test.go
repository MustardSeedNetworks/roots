// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
)

var formTime = time.Date(2026, 12, 26, 1, 2, 3, 0, time.UTC)

// firstForm is each of the updater's files with every field it can have, as written in
// format 1, which has no number. The lines never change. A field that is added belongs in
// a later format with readableFrom 1: a release of format 1 refuses a file without a
// number that has one more, and cannot finish what it is about.
var firstForm = map[string]struct {
	holds any
	line  string
}{
	SettingsName: {
		Settings{Mode: ModeCheck, Source: "https://mirror.example"},
		`{"mode":"check","source":"https://mirror.example"}`,
	},
	RequestName: {
		Request{Action: ActionRollback, Trigger: TriggerRequest, RequestedAt: formTime, AskedAt: formTime, By: "admin", Version: "1.0.0"},
		`{"action":"rollback","trigger":"request","requestedAt":"2026-12-26T01:02:03Z","askedAt":"2026-12-26T01:02:03Z","by":"admin","version":"1.0.0"}`,
	},
	StatusName: {
		Status{
			At: formTime, Outcome: OutcomeRolledBack, From: "1.0.0", To: "1.1.0", Error: "why", Cause: CauseStartLimit,
			Process: 7, NextTry: formTime,
		},
		`{"at":"2026-12-26T01:02:03Z","outcome":"rolled_back","from":"1.0.0","to":"1.1.0","error":"why","cause":"start_limit","process":7,"nextTry":"2026-12-26T01:02:03Z"}`,
	},
	RollbackName: {
		RollbackPoint{Version: "1.0.0", ReplacedBy: "1.1.0", At: formTime},
		`{"version":"1.0.0","replacedBy":"1.1.0","at":"2026-12-26T01:02:03Z"}`,
	},
	UndoneName: {
		undoneRecord{
			UndoneUpdate: UndoneUpdate{Version: "1.1.0", At: formTime, Reason: "why", Cause: CauseStartLimit, Until: formTime, Room: 5},
			Capped:       formTime, State: 6,
		},
		`{"version":"1.1.0","at":"2026-12-26T01:02:03Z","reason":"why","cause":"start_limit","until":"2026-12-26T01:02:03Z","room":5,"capped":"2026-12-26T01:02:03Z","state":6}`,
	},
	UndoneLogName: {
		undoneLog{At: formTime, Lines: []string{"a line"}},
		`{"at":"2026-12-26T01:02:03Z","lines":["a line"]}`,
	},
	undoRoomName: {
		undoRoom{Version: "1.1.0", Place: "/var/lib", Copy: 1, Held: 2},
		`{"version":"1.1.0","place":"/var/lib","copy":1,"held":2}`,
	},
	folderName:     {dataFolder{Path: "/var/lib/widget"}, `{"path":"/var/lib/widget"}`},
	noRoomName:     {noRoom{Version: "1.1.0", Need: 3}, `{"version":"1.1.0","need":3}`},
	noDataRoomName: {noRoom{Version: "1.1.0", Need: 3}, `{"version":"1.1.0","need":3}`},
	roomAskedName:  {roomAsked{Start: "one"}, `{"start":"one"}`},
	unansweredName: {unanswered{Version: "1.1.0"}, `{"version":"1.1.0"}`},
	LiveName:       {liveMark{State: "newer"}, `{"state":"newer"}`},
	attemptName: {
		attempt{From: "1.0.0", To: "1.1.0", Down: true, Restart: true},
		`{"from":"1.0.0","to":"1.1.0","down":true,"restart":true}`,
	},
	askedName: {askedMark{Down: true}, `{"down":true}`},
	holdName:  {hold{Version: "1.1.0"}, `{"version":"1.1.0"}`},
	begunFile: {begunUpdate{Version: "1.1.0", At: formTime}, `{"version":"1.1.0","at":"2026-12-26T01:02:03Z"}`},
	aboutName: {aboutReplaced{At: formTime, Release: "1.1.0"}, `{"at":"2026-12-26T01:02:03Z","release":"1.1.0"}`},
	removalName: {
		entryRemoval{
			Version: "1.1.0", Name: "Widget 1.0.0", Parts: []string{"service"}, Certificate: "ab", Tries: 1, Running: true, GaveUp: true,
		},
		`{"version":"1.1.0","name":"Widget 1.0.0","parts":["service"],"certificate":"ab","tries":1,"running":true,"gaveUp":true}`,
	},
	stoppedName: {
		stoppedNote{Began: formTime, At: formTime},
		`{"began":"2026-12-26T01:02:03Z","at":"2026-12-26T01:02:03Z"}`,
	},
	settlingName: {
		settling{Boot: "b", Tries: 1, Last: formTime, Stop: formTime},
		`{"boot":"b","tries":1,"last":"2026-12-26T01:02:03Z","stop":"2026-12-26T01:02:03Z"}`,
	},
	triesName: {
		requestTries{
			Request: Request{Action: ActionInstall, Trigger: TriggerRequest, RequestedAt: formTime, AskedAt: formTime, By: "admin", Version: "1.1.0"},
			Tries:   1,
		},
		`{"request":{"action":"install","trigger":"request","requestedAt":"2026-12-26T01:02:03Z","askedAt":"2026-12-26T01:02:03Z","by":"admin","version":"1.1.0"},"tries":1}`,
	},
	askedBeforeName: {
		askedBefore{
			Boot: "b", Noted: formTime,
			Request: Request{Action: ActionInstall, Trigger: TriggerRequest, RequestedAt: formTime, AskedAt: formTime, By: "admin", Version: "1.1.0"},
		},
		`{"boot":"b","request":{"action":"install","trigger":"request","requestedAt":"2026-12-26T01:02:03Z","askedAt":"2026-12-26T01:02:03Z","by":"admin","version":"1.1.0"},"noted":"2026-12-26T01:02:03Z"}`,
	},
	waitingName: {
		waiting{Boot: "b", Since: formTime, Said: formTime},
		`{"boot":"b","since":"2026-12-26T01:02:03Z","said":"2026-12-26T01:02:03Z"}`,
	},
	keptsettings.FileName: {keptsettings.Settings{Environment: []string{"A=b"}}, `{"environment":["A=b"]}`},
	"widget.exe.old.json": {programRecord{Version: "1.0.0", Firewall: true}, `{"version":"1.0.0","firewall":true}`},
}

func TestTheFirstFormDoesNotChange(t *testing.T) {
	for name, file := range firstForm {
		t.Run(name, func(t *testing.T) {
			wantEveryField(t, reflect.ValueOf(file.holds))
			written, err := json.Marshal(file.holds)
			if err != nil || string(written) != file.line {
				t.Errorf("written as %s, %v\nwant       %s", written, err, file.line)
			}
			// The rule of a release that knows no numbers.
			first := reflect.New(reflect.TypeOf(file.holds))
			strict := json.NewDecoder(bytes.NewReader(written))
			strict.DisallowUnknownFields()
			if err = strict.Decode(first.Interface()); err != nil || !reflect.DeepEqual(first.Elem().Interface(), file.holds) {
				t.Errorf("read without numbers as %+v, %v", first.Elem(), err)
			}
			read := reflect.New(reflect.TypeOf(file.holds))
			if err = decodeStrict([]byte(file.line), name, read.Interface()); err != nil || !reflect.DeepEqual(read.Elem().Interface(), file.holds) {
				t.Errorf("read as %+v, %v", read.Elem(), err)
			}
		})
	}
}

// wantEveryField refuses a value with an empty field: a new one that is left out when empty
// would go unnoticed.
func wantEveryField(t *testing.T, v reflect.Value) {
	t.Helper()
	for i := range v.NumField() {
		field, value := v.Type().Field(i), v.Field(i)
		if value.IsZero() && field.Tag.Get("json") != "-" {
			t.Errorf("%s has nothing in %s", v.Type(), field.Name)
		}
		if field.Anonymous {
			wantEveryField(t, value)
		}
	}
}

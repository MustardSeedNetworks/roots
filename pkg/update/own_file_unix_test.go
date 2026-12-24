// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update

import (
	"io/fs"
	"syscall"
	"testing"
	"testing/fstest"
)

func TestOnlyAFileOfOnesOwnIsTrusted(t *testing.T) {
	const own = 501
	for name, tc := range map[string]struct {
		mode    fs.FileMode
		sys     any
		trusted bool
	}{
		"own":                      {0o600, &syscall.Stat_t{Uid: own}, true},
		"own, others can read":     {0o644, &syscall.Stat_t{Uid: own}, true},
		"own, its group can write": {0o620, &syscall.Stat_t{Uid: own}, false},
		"own, anyone can write":    {0o602, &syscall.Stat_t{Uid: own}, false},
		"of another user":          {0o600, &syscall.Stat_t{Uid: own + 1}, false},
		"of root":                  {0o600, &syscall.Stat_t{Uid: 0}, false},
		"of nobody one can name":   {0o600, nil, false},
	} {
		info, err := fstest.MapFS{"record": {Mode: tc.mode, Sys: tc.sys}}.Stat("record")
		if err != nil {
			t.Fatal(err)
		}
		if err = checkOwnFile(info, own); (err == nil) != tc.trusted {
			t.Errorf("%s: %v, want trusted = %v", name, err, tc.trusted)
		}
	}
}

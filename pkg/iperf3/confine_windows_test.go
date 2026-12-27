// SPDX-License-Identifier: BUSL-1.1

package iperf3

import (
	"slices"
	"testing"
)

func TestWithPathReplacesEveryPath(t *testing.T) {
	got := withPath([]string{"SystemRoot=C:\\Windows", "Path=C:\\tools", "=C:=C:\\", "TEMP=C:\\t"}, "C:\\iperf3", "C:\\Windows\\system32")
	want := []string{"PATH=C:\\iperf3;C:\\Windows\\system32", "SystemRoot=C:\\Windows", "=C:=C:\\", "TEMP=C:\\t"}
	if !slices.Equal(got, want) {
		t.Errorf("withPath = %q; want %q", got, want)
	}
}

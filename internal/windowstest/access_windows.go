// SPDX-License-Identifier: BUSL-1.1

package windowstest

import (
	"fmt"
	"sort"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// GrantedACEs returns each allow ACE as "SID mask", sorted, with any other
// ACE type reported as-is so it fails the comparison.
func GrantedACEs(t testing.TB, descriptor *windows.SECURITY_DESCRIPTOR) []string {
	t.Helper()
	dacl, _, err := descriptor.DACL()
	if err != nil || dacl == nil {
		t.Fatalf("read key DACL: %v (nil: %v)", err, dacl == nil)
	}
	var aces []string
	for index := range uint32(dacl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, index, &ace); err != nil {
			t.Fatalf("read ACE %d: %v", index, err)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		entry := fmt.Sprintf("%s %#x", sid, ace.Mask)
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags != 0 {
			entry = fmt.Sprintf("type %d flags %#x for %s", ace.Header.AceType, ace.Header.AceFlags, entry)
		}
		aces = append(aces, entry)
	}
	sort.Strings(aces)
	return aces
}

// Give replaces the access list of path.
func Give(t testing.TB, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
}

// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	msi                    = windows.NewLazySystemDLL("msi.dll")
	msiEnumRelatedProducts = msi.NewProc("MsiEnumRelatedProductsW")
	msiGetProductInfo      = msi.NewProc("MsiGetProductInfoW")
)

// forTheComputer is the AssignmentType of a package that is not one user's alone.
const forTheComputer = "1"

func (thisComputer) versions(upgradeCode string) ([]entry, error) {
	related, err := windows.UTF16PtrFromString("{" + upgradeCode + "}")
	if err != nil {
		return nil, err
	}
	var versions []entry
	var unread error
	for i := uintptr(0); ; i++ {
		var product [39]uint16 // a GUID in braces, and the 0 after it
		code, _, _ := msiEnumRelatedProducts.Call(uintptr(unsafe.Pointer(related)), 0, i, uintptr(unsafe.Pointer(&product[0])))
		if windows.Errno(code) == windows.ERROR_NO_MORE_ITEMS {
			return versions, unread
		}
		if code != 0 {
			return versions, errors.Join(unread, fmt.Errorf("list the installed versions: %w", windows.Errno(code)))
		}
		// One that was cut off can be on record in part.
		assignment, assignmentErr := productInfo(&product[0], "AssignmentType")
		version, versionErr := productInfo(&product[0], "VersionString")
		unread = errors.Join(unread, assignmentErr, versionErr)
		if assignment == forTheComputer && versionErr == nil {
			versions = append(versions, entry{windows.UTF16ToString(product[:]), version})
		}
	}
}

func productInfo(product *uint16, name string) (string, error) {
	property, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return "", err
	}
	var value [256]uint16
	size := uint32(len(value))
	code, _, _ := msiGetProductInfo.Call(uintptr(unsafe.Pointer(product)), uintptr(unsafe.Pointer(property)),
		uintptr(unsafe.Pointer(&value[0])), uintptr(unsafe.Pointer(&size)))
	if code != 0 {
		return "", fmt.Errorf("read %s of an installed version: %w", name, windows.Errno(code))
	}
	return windows.UTF16ToString(value[:]), nil
}

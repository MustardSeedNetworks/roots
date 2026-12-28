// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package msihelper

import (
	"errors"
	"io"
)

// Only Windows has these. The rest is built and tested everywhere.
var errNotWindows = errors.New("the installer's program runs on Windows only")

func programFiles() (string, error) { return "", errNotWindows }

func programData() (string, error) { return "", errNotWindows }

func inSystem(name string) (string, error) { return `C:\Windows\System32\` + name, nil }

func systemOf(Product) system { return nil }

func startNoteOf(string) (*startNote, error) { return nil, errNotWindows }

func reportEvent(string, string) error { return errNotWindows }

func withHost(string, func(host) error) error { return errNotWindows }

func inUpgrade(_ string, _ io.Writer, step func() error) error { return step() }

func ownerOf(string) string { return "another account" }

// SPDX-License-Identifier: BUSL-1.1

// Package keptsettings finds the settings of a Windows service again that an
// update keeps in its own folder. Undoing an update registers the service anew,
// without its settings, and those say where that folder is. Until they are back,
// a key only administrators can write names it.
package keptsettings

// FileName is the file in the folder.
const FileName = "service.json"

// MaxBytes bounds it. Windows documents 1 MiB as the most a registry value
// should hold, and JSON can write a byte as six.
const MaxBytes = 8 << 20

// Settings is what the file holds.
type Settings struct {
	Environment []string `json:"environment"`
}

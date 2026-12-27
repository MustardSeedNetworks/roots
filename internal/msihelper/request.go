// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// dropRequest removes an update that somebody asked for and that has not begun. The data
// stay after an uninstall, and the next install would begin with it. Hardly anything writes one
// any more: the service is gone, and [checkUpdate] refuses the uninstall while an updater runs,
// unless the program cannot answer.
//
// It relies on a data folder that only administrators can change. Anybody else who could might
// lead it elsewhere.
func dropRequest(s setup) error {
	data, err := os.OpenRoot(s.data)
	if err == nil {
		err = errors.Join(data.Remove(updateRequest), data.Close())
	}
	text := ""
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		text = fmt.Sprintf("An update that somebody asked for still waits (%v). If %s is installed again, it can begin with that. "+
			"Delete %s by hand", err, s.Name, filepath.Join(s.data, updateRequest))
	}
	return s.leave("DiscardSettings", text)
}

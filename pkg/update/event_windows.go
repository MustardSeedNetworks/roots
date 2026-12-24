// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"

	"golang.org/x/sys/windows/svc/eventlog"
)

// writeEvent writes message to the Application event log under source, the service's
// name, as the service itself does.
func writeEvent(source string, failed bool, message string) error {
	log, err := eventlog.Open(source)
	if err != nil {
		return err
	}
	if failed {
		err = log.Error(1, message)
	} else {
		err = log.Warning(1, message)
	}
	return errors.Join(err, log.Close())
}

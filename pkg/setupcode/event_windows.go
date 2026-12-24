// SPDX-License-Identifier: BUSL-1.1

package setupcode

import "golang.org/x/sys/windows/svc/eventlog"

// reportEvent writes cause to the Application event log under program's name.
func reportEvent(program string, cause error) {
	log, err := eventlog.Open(program)
	if err != nil {
		return
	}
	defer func() { _ = log.Close() }()
	_ = log.Error(1, cause.Error())
}

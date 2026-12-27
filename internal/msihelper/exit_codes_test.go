// SPDX-License-Identifier: BUSL-1.1

package msihelper_test

import (
	"testing"

	"github.com/MustardSeedNetworks/roots/internal/msihelper"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

func TestTheExitCodesAreTheUpdaters(t *testing.T) {
	if msihelper.ExitUnfinished != update.ExitUnfinished || msihelper.ExitCannotTell != update.ExitCannotTell {
		t.Error("the exit codes differ from the update package's")
	}
}

func TestTheWaitingRequestIsTheUpdaters(t *testing.T) {
	if msihelper.UpdateRequest != update.RequestName {
		t.Errorf("it is %s here and %s in the update package", msihelper.UpdateRequest, update.RequestName)
	}
}

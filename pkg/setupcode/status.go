// SPDX-License-Identifier: BUSL-1.1

package setupcode

import (
	"errors"
	"fmt"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// DefaultUsername is the administrator name the setup page and
// `<product> setup` offer until the operator picks another.
const DefaultUsername = "admin"

// Updates is the operator's update choice at setup: "on" looks for releases
// once setup completes, "off" is the air-gapped choice and never calls out.
// update.SaveSetupChoice persists it.
type Updates string

// The two choices. On is the default the setup page pre-selects.
const (
	UpdatesOn  Updates = "on"
	UpdatesOff Updates = "off"
)

// ErrUpdates reports an update choice that is neither on nor off.
var ErrUpdates = errors.New(`updates must be "on" or "off"`)

// Validate refuses anything but on or off; an empty choice is refused too, so
// a setup page that forgot the step cannot turn updates on silently. A
// headless setup flag defaults to [UpdatesOn] before it is validated.
func (u Updates) Validate() error {
	if u != UpdatesOn && u != UpdatesOff {
		return fmt.Errorf("%w, not %q", ErrUpdates, string(u))
	}
	return nil
}

// Status is the body of GET /api/v1/setup/status in every product. While
// setup is pending it says how an administrator on the host reads the code;
// once claimed it is just {"needsSetup": false}, so an unauthenticated caller
// never learns the administrator's name.
type Status struct {
	NeedsSetup      bool                `json:"needsSetup"`
	DefaultUsername string              `json:"defaultUsername,omitempty"`
	SetupCodeStep   *securedir.HostStep `json:"setupCodeStep,omitempty"`
	ExpiresAt       *time.Time          `json:"expiresAt,omitempty"`
	// DefaultUpdates is the update choice the page pre-selects.
	DefaultUpdates Updates `json:"defaultUpdates,omitempty"`
}

// CompleteRequest is the body of POST /api/v1/setup/complete in every
// product. Code is checked first; Username follows credstore.ValidateUsername;
// Updates must pass [Updates.Validate] and is persisted with
// update.SaveSetupChoice before the install is marked claimed.
type CompleteRequest struct {
	Code     string  `json:"code"`
	Username string  `json:"username"`
	Password string  `json:"password"`
	Updates  Updates `json:"updates"`
}

// PendingStatus is the status of an unclaimed install whose outstanding code
// is issued.
func PendingStatus(issued Issued) Status {
	step := securedir.ReadStep(issued.Path)
	expires := issued.ExpiresAt.UTC()
	return Status{
		NeedsSetup:      true,
		DefaultUsername: DefaultUsername,
		SetupCodeStep:   &step,
		ExpiresAt:       &expires,
		DefaultUpdates:  UpdatesOn,
	}
}

// Unavailable is the answer to GET /api/v1/setup/status and POST
// /api/v1/setup/complete while setup is pending but the product cannot write
// its setup code: a 503 whose hint names the two ways out, fixing the cause the
// log records or claiming the install headlessly, which needs no code. command
// is the product's CLI name, such as "seed". cause is logged, never sent; nil
// is allowed when the product logged it already.
func Unavailable(command string, cause error) *apierr.Error {
	return apierr.Wrap(cause, apierr.Unavailable,
		"Setup is unavailable: the service could not write the one-time setup code.",
		"The service log names why. Fix it and try again; no restart is needed. Or stop the service and claim "+
			"the install from a shell on this host with `"+command+" setup --generate-password`.")
}

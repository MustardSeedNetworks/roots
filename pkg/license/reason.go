// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"errors"
	"fmt"
	"time"
)

// Reason is why a license key, the saved activation or a trial was not accepted. The
// set is closed and is the wire value products send to their UI and CLI; each
// has an operator-facing message and a next step.
//
// Telling these apart costs nothing in security: verification is offline
// against a public key the binary already ships, so a forger learns nothing
// from "the signature does not verify" that the code does not already say.
// What the operator gains is the difference between "you pasted half the key"
// and "this key is for another product".
type Reason string

const (
	// ReasonMalformed: not a license key at all, or a truncated paste.
	ReasonMalformed Reason = "malformed"
	// ReasonBadSignature: shaped like a key, but the Ed25519 signature does not
	// verify (altered, or not issued by the fleet key).
	ReasonBadSignature Reason = "bad_signature"
	// ReasonUnsupportedVersion: signed, but in a payload version this build
	// does not read.
	ReasonUnsupportedVersion Reason = "unsupported_version"
	// ReasonWrongProduct: genuinely signed for another product.
	ReasonWrongProduct Reason = "wrong_product"
	// ReasonUnknownTier: signed for this product, with a tier this build does
	// not know.
	ReasonUnknownTier Reason = "unknown_tier"
	// ReasonCodeMismatch: signed, but its product code contradicts its tier;
	// the key was issued incorrectly.
	ReasonCodeMismatch Reason = "code_mismatch"
	// ReasonExpired: authentic, and its term has run out.
	ReasonExpired Reason = "expired"
	// ReasonWithdrawn: authentic, and no longer accepted.
	ReasonWithdrawn Reason = "withdrawn"
	// ReasonTrialUsed: a trial was refused because this device already had a
	// license or a trial, which was removed since.
	ReasonTrialUsed Reason = "trial_used"
	// ReasonWrongDevice: the saved activation will not open on this device. It
	// is sealed with a key derived from the device fingerprint, so a file
	// copied from another machine, one from before that fingerprint changed and
	// a damaged one fail identically; the message names no cause.
	ReasonWrongDevice Reason = "wrong_device"
	// ReasonNewerVersion: a newer version saved the activation in a form that this one
	// cannot read, and an update was then undone or rolled back.
	ReasonNewerVersion Reason = "newer_version"

	// The rest are in the error of [GenerateFingerprint] and [NewManagerWithDir]:
	// this host gives no machine identity to bind a license to.

	// ReasonNoMachineID: a Linux host or container has no valid machine ID.
	ReasonNoMachineID Reason = "no_machine_id"
	// ReasonMachineIDUnreadable: a Linux host has one that cannot be read.
	ReasonMachineIDUnreadable Reason = "machine_id_unreadable"
	// ReasonNoMachineGUID: Windows gives no valid MachineGuid.
	ReasonNoMachineGUID Reason = "no_machine_guid"
	// ReasonNoPlatformUUID: macOS gives no platform UUID.
	ReasonNoPlatformUUID Reason = "no_platform_uuid"
)

// Reasons are all of them, so that a product can test that it knows each one.
func Reasons() []Reason {
	return []Reason{
		ReasonMalformed, ReasonBadSignature, ReasonUnsupportedVersion, ReasonWrongProduct,
		ReasonUnknownTier, ReasonCodeMismatch, ReasonExpired, ReasonWithdrawn, ReasonTrialUsed,
		ReasonWrongDevice, ReasonNewerVersion, ReasonNoMachineID, ReasonMachineIDUnreadable, ReasonNoMachineGUID, ReasonNoPlatformUUID,
	}
}

// Hint is the operator's next step for r.
func (r Reason) Hint() string {
	switch r {
	case ReasonMalformed:
		return "Paste the whole key exactly as issued: it starts with MSN1. and contains two dots, with no spaces or line breaks."
	case ReasonBadSignature:
		return "Enter a new license key. If this is already your newest one, copy it again from your license email. If it still fails, contact support and name your order. Do not send the key."
	case ReasonUnsupportedVersion, ReasonUnknownTier:
		return "Upgrade to the current release, then activate the key again."
	case ReasonWrongProduct:
		return "Use the key issued for this product; each product has its own key."
	case ReasonCodeMismatch:
		return "Contact support and name your order: the key was issued incorrectly and needs replacing. Do not send the key."
	case ReasonExpired:
		return "To renew, contact Mustard Seed Networks, then enter the new key here."
	case ReasonWithdrawn:
		return "Contact Mustard Seed Networks for a new key, then enter it here."
	case ReasonTrialUsed:
		return "Enter a license key to use the paid features."
	case ReasonWrongDevice:
		return "Enter your current license key."
	case ReasonNewerVersion:
		return "Install the newer version again, or enter your license key. If you remove the license instead, " +
			"the newer version also needs the key again."
	case ReasonNoMachineID:
		return "Outside a container, run `systemd-machine-id-setup` as root; without systemd, run `dbus-uuidgen --ensure=" +
			machineIDPath + "`, and only if that file is empty or not valid, delete it first. For a container, keep " +
			"the output of `systemd-id128 new` in a file of its own and mount it at " + machineIDPath +
			". Then restart the service."
	case ReasonMachineIDUnreadable:
		return "Run `chmod 444 " + machineIDPath + "` as root, then restart the service."
	case ReasonNoMachineGUID:
		return "In 64-bit PowerShell as an administrator, run `Get-ItemProperty HKLM:\\" + machineGUIDKey +
			" MachineGuid`. If it shows no GUID, run `New-ItemProperty HKLM:\\" + machineGUIDKey +
			" MachineGuid -Value (New-Guid).Guid -Force`. Then restart the service."
	case ReasonNoPlatformUUID:
		return "Restart the Mac. If the problem continues, contact support."
	}
	return ""
}

// RejectError is a typed rejection: the reason, the operator-facing message
// and the internal error that produced it. errors.As finds it in the chain of
// [Manager.LoadError], and [Info] and [ActivationResult] carry its fields.
type RejectError struct {
	Reason  Reason
	Message string
	err     error
}

func (e *RejectError) Error() string { return e.Message }

// Unwrap exposes the internal cause for logs and tests.
func (e *RejectError) Unwrap() error { return e.err }

// Hint is the operator's next step.
func (e *RejectError) Hint() string { return e.Reason.Hint() }

func reject(reason Reason, message string, cause error) *RejectError {
	return &RejectError{Reason: reason, Message: message, err: cause}
}

var (
	errMalformed    = errors.New("malformed license token")
	errBadScheme    = errors.New("unrecognized license token scheme")
	errBadSignature = errors.New("license signature verification failed")
	errBadPayload   = errors.New("license payload is not valid")
)

func rejectMalformed(cause error) *RejectError {
	return reject(ReasonMalformed, "This is not a complete license key.", cause)
}

func rejectBadSignature() *RejectError {
	return reject(ReasonBadSignature,
		"This license key is not valid. It was altered, or a new key has replaced it.",
		errBadSignature)
}

func rejectExpired(at time.Time) *RejectError {
	return reject(ReasonExpired,
		fmt.Sprintf("The license expired on %s (UTC).", at.UTC().Format(time.DateOnly)), nil)
}

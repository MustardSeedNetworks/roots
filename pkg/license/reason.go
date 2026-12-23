// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"errors"
	"fmt"
	"time"
)

// Reason is why a license key, or the saved activation, was not accepted. The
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
	// ReasonWrongDevice: the saved activation will not open on this device. It
	// is sealed with a key derived from the device fingerprint, so a file
	// copied from another machine and a damaged file fail identically; the
	// message names both.
	ReasonWrongDevice Reason = "wrong_device"
)

// Hint is the operator's next step for r.
func (r Reason) Hint() string {
	switch r {
	case ReasonMalformed:
		return "Paste the whole key exactly as issued: it starts with MSN1. and contains two dots, with no spaces or line breaks."
	case ReasonBadSignature:
		return "Copy the key again from your license email. If it still fails, contact support with the key."
	case ReasonUnsupportedVersion, ReasonUnknownTier:
		return "Upgrade to the current release, then activate the key again."
	case ReasonWrongProduct:
		return "Use the key issued for this product; each product has its own key."
	case ReasonCodeMismatch:
		return "Contact support with the key: it was issued incorrectly and needs replacing."
	case ReasonExpired:
		return "To renew, contact Mustard Seed Networks, then enter the new key here."
	case ReasonWrongDevice:
		return "Activate your license key again on this device."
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
		"The license key's signature does not verify: the key was altered, or it was not issued for this fleet.",
		errBadSignature)
}

func rejectExpired(at time.Time) *RejectError {
	return reject(ReasonExpired,
		fmt.Sprintf("The license expired on %s.", at.UTC().Format(time.DateOnly)), nil)
}

// SPDX-License-Identifier: BUSL-1.1

//go:build darwin

package truststore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

const darwinStore = "macOS System Keychain (" + systemKeychain + ")"

func installPlatform(ctx context.Context, _ string, cd certData) (Result, error) {
	// `security add-trusted-cert -d -k <keychain> <cert>` installs the cert
	// and applies SSL trust. Requires root (the binary is meant to be run
	// under sudo) — security(1) will prompt otherwise.
	err := withTempCert(cd.pem, func(path string) error {
		cmd := exec.CommandContext(ctx, "security",
			"add-trusted-cert", "-d", "-r", "trustRoot",
			"-k", systemKeychain, path)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return securityFailed(ctx, "add-trusted-cert", out, err)
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	return Result{Stores: []string{darwinStore}}, nil
}

// securityFailed explains a failed change to the trust settings. macOS may ask
// for an administrator's password in a window even when security(1) runs as
// root, and security(1) waits, silent, until someone answers.
func securityFailed(ctx context.Context, verb string, out []byte, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("security %s: nobody answered the window in which macOS asks for "+
			"an administrator's password: %w", verb, ctx.Err())
	}
	return fmt.Errorf("security %s: %s: %w", verb, trimError(out), err)
}

// uninstallPlatform drops the admin trust settings for exactly this
// certificate (remove-trusted-cert matches on the certificate data), then
// deletes it from the keychain by SHA-256 hash, never by name: another
// certificate with the same common name must survive. A certificate with no
// trust settings, or already gone from the keychain, counts as removed.
func uninstallPlatform(ctx context.Context, _ string, cd certData) (Result, error) {
	err := withTempCert(cd.pem, func(path string) error {
		cmd := exec.CommandContext(ctx, "security", "remove-trusted-cert", "-d", path)
		out, err := cmd.CombinedOutput()
		if err != nil && !keychainItemMissing(out) {
			return securityFailed(ctx, "remove-trusted-cert", out, err)
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	args := securityDeleteArgs(cd.cert)
	out, err := exec.CommandContext(ctx, "security", args...).CombinedOutput()
	if err != nil && !keychainItemMissing(out) {
		return Result{}, fmt.Errorf("security %s: %s: %w", strings.Join(args, " "), trimError(out), err)
	}
	return Result{Stores: []string{darwinStore}}, nil
}

// trustedPlatform lists the system keychain's certificates named commonName.
// find-certificate -c matches a substring, so parseCerts keeps exact names
// only; it exits non-zero when nothing matches.
func trustedPlatform(ctx context.Context, _, commonName string) (found []certData, skipped []string, err error) {
	out, err := exec.CommandContext(ctx, "security", "find-certificate", "-a", "-p", "-c", commonName,
		systemKeychain).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(bytes.TrimSpace(out)) == 0 {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("security find-certificate: %w", err)
	}
	return parseCerts(out, commonName), nil, nil
}

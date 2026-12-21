// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package truststore

import (
	"context"
	"fmt"
	"os"
	"os/exec"
)

const windowsStore = "Windows Certificate Store (LocalMachine\\Root)"

// installPlatform installs the cert into the LocalMachine ROOT store using
// the built-in certutil.exe. Requires an elevated shell.
func installPlatform(ctx context.Context, _ string, cd certData) (Result, error) {
	err := withTempCert(cd.pem, func(path string) error {
		cmd := exec.CommandContext(ctx, "certutil.exe", "-addstore", "Root", path)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("certutil -addstore Root: %s: %w", trimError(out), err)
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	return Result{Stores: []string{windowsStore}}, nil
}

// uninstallPlatform removes the cert from the LocalMachine ROOT store by
// matching its raw DER bytes in PowerShell. A serial number is only unique per
// issuer and certutil's other identifiers are hashes or names, so the exact
// byte comparison is done by the OS against what the store holds.
func uninstallPlatform(ctx context.Context, _ string, cd certData) (Result, error) {
	args, env := powershellRemoveCmd(cd.cert)
	cmd := exec.CommandContext(ctx, "powershell.exe", args...)
	cmd.Env = powershellEnv(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return Result{}, fmt.Errorf("remove from LocalMachine\\Root: %s: %w", trimError(out), err)
	}
	removed, err := parseRemoved(out)
	if err != nil {
		return Result{}, err
	}
	if removed == 0 {
		return Result{Skipped: []string{windowsStore + ": certificate not present"}}, nil
	}
	return Result{Stores: []string{windowsStore}}, nil
}

// trustedPlatform lists LocalMachine\Root certificates whose subject common
// name is commonName.
func trustedPlatform(ctx context.Context, _, commonName string) ([]certData, error) {
	args, env := powershellListCmd(commonName)
	cmd := exec.CommandContext(ctx, "powershell.exe", args...)
	cmd.Env = powershellEnv(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("list LocalMachine\\Root: %s: %w", trimError(out), err)
	}
	return parseListed(out, commonName), nil
}

// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package truststore

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
)

const windowsStore = "Windows Certificate Store (LocalMachine\\Root)"

// systemTool is the absolute path of a program under the system directory.
// Tools run by absolute path, never a PATH lookup: the trust store is changed
// elevated, and PATH is the caller's. The directory is the kernel's answer
// (GetSystemDirectory), not %SystemRoot%, which the caller's environment sets.
func systemTool(elem ...string) (string, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return "", fmt.Errorf("locate the system directory: %w", err)
	}
	return filepath.Join(append([]string{dir}, elem...)...), nil
}

// powershellCommand runs script under Windows PowerShell 5.1 with env added to
// the caller's environment minus PSModulePath (see [powershellEnv]).
func powershellCommand(ctx context.Context, args, env []string) (*exec.Cmd, error) {
	powershell, err := systemTool("WindowsPowerShell", "v1.0", "powershell.exe")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, powershell, args...)
	cmd.Env = powershellEnv(os.Environ(), env...)
	return cmd, nil
}

// installPlatform installs the cert into the LocalMachine ROOT store using
// the built-in certutil.exe. Requires an elevated shell.
func installPlatform(ctx context.Context, _ string, cd certData) (Result, error) {
	err := withTempCert(cd.pem, func(path string) error {
		certutil, err := systemTool("certutil.exe")
		if err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, certutil, "-addstore", "Root", path)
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
	cmd, err := powershellCommand(ctx, args, env)
	if err != nil {
		return Result{}, err
	}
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
func trustedPlatform(ctx context.Context, _, commonName string) (found []certData, skipped []string, err error) {
	args, env := powershellListCmd(commonName)
	cmd, err := powershellCommand(ctx, args, env)
	if err != nil {
		return nil, nil, err
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, nil, fmt.Errorf("list LocalMachine\\Root: %s: %w", trimError(out), err)
	}
	return parseListed(out, commonName), nil, nil
}

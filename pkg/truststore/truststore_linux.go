// SPDX-License-Identifier: BUSL-1.1

//go:build linux

package truststore

import (
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
)

// pathExists reports whether a filesystem path exists. Used by
// detectLinuxStore to pick the trust-store layout the host uses.
func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// linuxStore describes how a particular Linux distribution stores its
// system-wide trust anchors and how to refresh the bundle afterwards.
//
// Refresh is a closure rather than a string slice so the gosec G204
// "exec from variable" rule sees literal argument lists at the call
// site. Each detectLinuxStore branch wires in its distribution-specific
// command directly.
type linuxStore struct {
	// AnchorDir is the directory CA-trust source PEMs go into.
	AnchorDir string
	// Suffix is the file extension expected by the distribution
	// (".crt" for Debian, ".pem" for RHEL/SUSE).
	Suffix string
	// SuffixOnly marks a distribution that ignores files without Suffix.
	SuffixOnly bool
	// Label is a human-readable name used in Result.Stores.
	Label string
	// RefreshLabel is the command string shown in error messages
	// (e.g. "update-ca-trust extract").
	RefreshLabel string
	// Refresh runs the post-write bundle refresh and returns the
	// combined stdout/stderr for diagnostics.
	Refresh func(context.Context) ([]byte, error)
	// Prune is Refresh after an anchor is removed, where that takes a
	// different command; nil means Refresh.
	Prune func(context.Context) ([]byte, error)
}

// detectLinuxStore inspects the filesystem and returns the trust-store
// layout the current host uses, or false if none is recognized.
func detectLinuxStore() (linuxStore, bool) {
	candidates := []linuxStore{
		{
			AnchorDir:    "/usr/local/share/ca-certificates",
			Suffix:       ".crt",
			SuffixOnly:   true,
			Label:        "Debian/Ubuntu system CA bundle",
			RefreshLabel: "update-ca-certificates",
			Refresh: func(ctx context.Context) ([]byte, error) {
				return exec.CommandContext(ctx, "update-ca-certificates").CombinedOutput()
			},
			// Without --fresh, Debian's script leaves the removed anchor's
			// links dangling in /etc/ssl/certs until another one is added.
			Prune: func(ctx context.Context) ([]byte, error) {
				return exec.CommandContext(ctx, "update-ca-certificates", "--fresh").CombinedOutput()
			},
		},
		{
			AnchorDir:    "/etc/pki/ca-trust/source/anchors",
			Suffix:       ".pem",
			Label:        "RHEL/Fedora system CA bundle",
			RefreshLabel: "update-ca-trust extract",
			Refresh: func(ctx context.Context) ([]byte, error) {
				return exec.CommandContext(ctx, "update-ca-trust", "extract").CombinedOutput()
			},
		},
		{
			AnchorDir:    "/etc/ca-certificates/trust-source/anchors",
			Suffix:       ".crt",
			Label:        "Arch system CA bundle",
			RefreshLabel: "trust extract-compat",
			Refresh: func(ctx context.Context) ([]byte, error) {
				return exec.CommandContext(ctx, "trust", "extract-compat").CombinedOutput()
			},
		},
		{
			AnchorDir:    "/usr/share/pki/trust/anchors",
			Suffix:       ".pem",
			Label:        "openSUSE system CA bundle",
			RefreshLabel: "update-ca-certificates",
			Refresh: func(ctx context.Context) ([]byte, error) {
				return exec.CommandContext(ctx, "update-ca-certificates").CombinedOutput()
			},
		},
	}
	for _, c := range candidates {
		if pathExists(c.AnchorDir) {
			return c, true
		}
	}
	return linuxStore{}, false
}

// anchorName is the destination filename for the product's CA inside the
// host's anchor directory: "<name>-root" plus the distribution's suffix.
func (s linuxStore) anchorName(name string) string {
	return name + "-root" + s.Suffix
}

// anchorPath is the destination path for the product's CA inside the host's
// anchor directory, for display in Result messages.
func (s linuxStore) anchorPath(name string) string {
	return filepath.Join(s.AnchorDir, s.anchorName(name))
}

// trustAnchorMode is the on-disk permission set the system bundle
// refresh tooling expects: world-readable, owner-writable. The file
// contents are a public certificate and contain no secret material.
const trustAnchorMode os.FileMode = 0o644

// anchorWriteMode is the permission the anchor file is created at before
// the chmod to trustAnchorMode below (owner read/write only, so the file
// does not exist world-readable while its contents are being written).
// mnd's ignored-functions list covers [os.WriteFile] but not the
// identically-named [os.Root] method used here, so this is named rather
// than repeated as a literal.
const anchorWriteMode os.FileMode = 0o600

// writeAnchorFile writes pem to name inside root at trustAnchorMode, via
// the two-step create-then-chmod described by anchorWriteMode above.
//
// name is opened through an [os.Root] scoped to root, rather than a bare
// [os.WriteFile] on a joined path, so it cannot resolve outside root even
// via a symlink.
func writeAnchorFile(root, name string, pem []byte) (string, error) {
	r, err := opendir.Folder(root)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", root, err)
	}
	defer func() { _ = r.Close() }()

	dst := filepath.Join(root, name)
	if writeErr := r.WriteFile(name, pem, anchorWriteMode); writeErr != nil {
		return "", fmt.Errorf("write %s: %w", dst, writeErr)
	}
	if chmodErr := r.Chmod(name, trustAnchorMode); chmodErr != nil {
		return "", fmt.Errorf("chmod %s: %w", dst, chmodErr)
	}
	return dst, nil
}

func installPlatform(ctx context.Context, name string, cd certData) (Result, error) {
	store, ok := detectLinuxStore()
	if !ok {
		return Result{}, errNoStore
	}
	return installToStore(ctx, store, name, cd)
}

func uninstallPlatform(ctx context.Context, name string, cd certData) (Result, error) {
	store, ok := detectLinuxStore()
	if !ok {
		return Result{}, errNoStore
	}
	return uninstallFromStore(ctx, store, name, cd)
}

var errNoStore = errors.New(
	"no supported system CA directory found " +
		"(tried /usr/local/share/ca-certificates, /etc/pki/ca-trust/source/anchors, " +
		"/etc/ca-certificates/trust-source/anchors, /usr/share/pki/trust/anchors)")

// installToStore copies the certificate into store's anchor directory and
// refreshes the bundle. It takes the store as a value so tests drive it
// against a temporary directory and a stand-in Refresh instead of the host's
// real trust store.
func installToStore(ctx context.Context, store linuxStore, name string, cd certData) (Result, error) {
	dst, writeErr := writeAnchorFile(store.AnchorDir, store.anchorName(name), cd.pem)
	if writeErr != nil {
		return Result{}, writeErr
	}

	out, refreshErr := store.Refresh(ctx)
	if refreshErr != nil {
		return Result{}, fmt.Errorf(
			"%s: %s: %w", store.RefreshLabel, trimError(out), refreshErr)
	}

	return Result{
		Stores: []string{store.Label + " (" + dst + ")"},
	}, nil
}

// uninstallFromStore removes every anchor that is exactly cd's certificate: the
// product's file, and a copy of the same bytes someone added by hand.
func uninstallFromStore(ctx context.Context, store linuxStore, name string, cd certData) (Result, error) {
	root, err := opendir.Folder(store.AnchorDir)
	if err != nil {
		return Result{}, fmt.Errorf("open %s: %w", store.AnchorDir, err)
	}
	defer func() { _ = root.Close() }()
	anchors, err := store.anchors(root)
	if err != nil {
		return Result{}, err
	}

	res := Result{}
	for _, anchor := range anchors {
		dst := filepath.Join(store.AnchorDir, anchor)
		if !anchorHolds(root, anchor, cd) {
			if anchor == store.anchorName(name) {
				res.Skipped = append(res.Skipped, store.Label+": "+dst+" holds a different certificate, left in place")
			}
			continue
		}
		if removeErr := root.Remove(anchor); removeErr != nil {
			return Result{}, fmt.Errorf("remove %s: %w", dst, removeErr)
		}
		res.Stores = append(res.Stores, store.Label+" ("+dst+")")
	}
	if len(res.Stores) == 0 {
		if len(res.Skipped) > 0 {
			return res, nil
		}
		res.Skipped = append(res.Skipped, store.Label+": "+store.anchorPath(name)+" not present")
	}

	prune := store.Prune
	if prune == nil {
		prune = store.Refresh
	}
	out, refreshErr := prune(ctx)
	if refreshErr != nil {
		return res, fmt.Errorf(
			"%s: %s: %w", store.RefreshLabel, trimError(out), refreshErr)
	}
	return res, nil
}

// anchors lists the files in the anchor directory that the distribution reads
// certificates from. install-ca writes a regular file there, so a link or a
// deeper file is left out, although the distribution may trust it too.
func (s linuxStore) anchors(root *os.Root) ([]string, error) {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", s.AnchorDir, err)
	}
	var names []string
	for _, entry := range entries {
		if entry.Type().IsRegular() && (!s.SuffixOnly || filepath.Ext(entry.Name()) == s.Suffix) {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// anchorHolds reports whether the anchor file is exactly cd's certificate, so
// uninstalling one certificate never removes another that was written under
// the same file name.
func anchorHolds(root *os.Root, anchor string, cd certData) bool {
	data, err := root.ReadFile(anchor)
	if err != nil {
		return false
	}
	have, err := parseCert(data)
	return err == nil && have.cert.Equal(cd.cert)
}

// trustedPlatform lists the anchors whose subject common name is commonName.
func trustedPlatform(_ context.Context, name, commonName string) (found []certData, skipped []string, err error) {
	store, ok := detectLinuxStore()
	if !ok {
		return nil, nil, errNoStore
	}
	return trustedInStore(store, name, commonName)
}

// trustedInStore skips a file it can read no certificate from: one that is not
// the product's never stops the product from being uninstalled. The product's own
// is an error, since its certificate may still be trusted.
func trustedInStore(store linuxStore, name, commonName string) (found []certData, skipped []string, err error) {
	root, err := opendir.Folder(store.AnchorDir)
	if err != nil {
		return nil, nil, fmt.Errorf("open %s: %w", store.AnchorDir, err)
	}
	defer func() { _ = root.Close() }()
	anchors, err := store.anchors(root)
	if err != nil {
		return nil, nil, err
	}
	for _, anchor := range anchors {
		data, readErr := root.ReadFile(anchor)
		if readErr != nil && anchor == store.anchorName(name) {
			return nil, nil, fmt.Errorf("read %s: %w", store.anchorPath(name), readErr)
		}
		if block, _ := pem.Decode(data); block == nil {
			skipped = append(skipped, filepath.Join(store.AnchorDir, anchor))
			continue
		}
		found = append(found, parseCerts(data, commonName)...)
	}
	return found, skipped, nil
}

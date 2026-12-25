// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/buildinfo"
	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
	"github.com/MustardSeedNetworks/roots/pkg/instance"
)

const (
	// healthRequest bounds one question, so that a service that takes the
	// connection and says nothing is asked again.
	healthRequest = 5 * time.Second
	// maxHealthRequests bounds how many addresses are asked at once.
	maxHealthRequests = 32
	// maxBuildDoc caps how much of a /__version answer is read.
	maxBuildDoc = 4 << 10
)

var errNotServing = errors.New("the service is not serving its API yet")

// ServiceHealth is the [CLI.DaemonHealth] of a product that holds the instance
// lock in lockDir: the service that holds it must report the wanted version, with
// its web UI embedded.
//
// The service says where it listens, which may be one address only, and which
// certificate it serves there. Nothing else about that certificate counts: one
// that does not name the address, or has run out, says nothing about the release.
//
// pin returns the fingerprint ([httpserver.Fingerprint]) for a release that does
// not say it yet, which a rollback can bring back. It goes before v1.0.0 (F-168).
// The caller is root and the certificate is in a folder of the service's, so pin
// reads it with [runas.ReadFile].
//
// This is a health check and no authentication. The service's account can write
// the lock, the certificate and the answer, so a passing check says that a release
// that is in order works, and nothing about one that was taken over. That account
// does not choose where root connects either: only this host is asked.
func ServiceHealth(lockDir string, pin func() (string, error)) func(ctx context.Context, want string) error {
	return func(ctx context.Context, want string) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		// Testing the lock can refuse the start this waits for, of an older release
		// that tries once. An address left behind by a holder that is gone does not
		// answer, so only a step needs the test, and that holder has the lock.
		holder, err := instance.Published(lockDir)
		if err == nil && holder.Port == 0 && holder.Starting.Step != "" {
			var running bool
			if holder, running, err = instance.Probe(lockDir); err == nil && !running {
				return errNotServing
			}
		}
		switch {
		case errors.Is(err, fs.ErrNotExist) && !errors.Is(err, instance.ErrNotLockFile):
			return errNotServing
		case err != nil:
			return err
		case holder.Port == 0 && holder.Starting.Step != "":
			return &StartingError{holder.Starting}
		case holder.Port == 0:
			return errNotServing
		}
		targets, err := healthTargets(holder)
		if err != nil {
			return err
		}
		served := holder.Certificate
		if served == "" {
			if served, err = pin(); err != nil {
				return err
			}
		}
		return askTargets(ctx, targets, served, want)
	}
}

// askTargets returns nil once one of targets answers with the certificate served
// that it is the version want.
func askTargets(ctx context.Context, targets []string, served, want string) error {
	return anyHealthy(targets, func(target string) error {
		build, askErr := askBuild(ctx, target, served)
		if askErr != nil {
			return fmt.Errorf("ask the service at %s: %w", target, askErr)
		}
		if build.UIBuildHash == buildinfo.Unknown {
			build.UIBuildHash = ""
		}
		return CheckBuild(want, build.Version, build.UIBuildHash)
	})
}

// StartingError is the answer of a service that is alive and does not listen yet.
type StartingError struct{ instance.Starting }

func (e *StartingError) Error() string { return "the service is still starting: " + e.String() }

// anyHealthy returns nil once one target passes check, and otherwise what every
// one of them said. They are asked side by side, since one may never answer, and
// each is judged by itself: another copy of the product may answer at one.
func anyHealthy(targets []string, check func(target string) error) error {
	answers := make(chan error, len(targets))
	slots := make(chan struct{}, maxHealthRequests)
	for _, target := range targets {
		go func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			answers <- check(target)
		}()
	}
	var refused []error
	for range targets {
		err := <-answers
		if err == nil {
			return nil
		}
		refused = append(refused, err)
	}
	return errors.Join(refused...)
}

// healthTargets is where holder may be asked. That is the address it published,
// if it is one of this host's. A release from before the address was published may
// still listen on one of its own, so without one every address of this host is
// asked. Such a release that listens on a link-local address alone is not found.
func healthTargets(holder instance.Info) ([]string, error) {
	if holder.Port < 1 || holder.Port > 65535 {
		return nil, fmt.Errorf("the service published port %d, which is none", holder.Port)
	}
	if address := holder.Address; address.IsValid() {
		own, err := isOwnAddress(address)
		if err != nil {
			return nil, err
		}
		if !own {
			return nil, fmt.Errorf("the service published %s, which is not an address of this host", address)
		}
		return []string{holder.Dial()}, nil
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	targets := []string{holder.Dial()}
	for _, address := range hostAddresses(addrs) {
		target := instance.Info{Port: holder.Port, Address: address}.Dial()
		if !address.IsLoopback() && !address.IsLinkLocalUnicast() && !slices.Contains(targets, target) {
			targets = append(targets, target)
		}
	}
	return targets, nil
}

// isOwnAddress reports whether address is loopback, every address, or one that an
// interface of this host has. One with a zone has to be on that interface.
func isOwnAddress(address netip.Addr) (bool, error) {
	if address.IsUnspecified() || address.IsLoopback() && address.Zone() == "" {
		return true, nil
	}
	addrs, err := net.InterfaceAddrs()
	if zone := address.Zone(); zone != "" {
		device, zoneErr := net.InterfaceByName(zone)
		if index, numErr := strconv.Atoi(zone); zoneErr != nil && numErr == nil {
			device, zoneErr = net.InterfaceByIndex(index)
		}
		if zoneErr != nil {
			return false, fmt.Errorf("the service published %s: %w", address, zoneErr)
		}
		addrs, err = device.Addrs()
	}
	return slices.Contains(hostAddresses(addrs), address.WithZone("")), err
}

func hostAddresses(addrs []net.Addr) []netip.Addr {
	var addresses []netip.Addr
	for _, addr := range addrs {
		if prefix, err := netip.ParsePrefix(addr.String()); err == nil {
			addresses = append(addresses, prefix.Addr().Unmap())
		}
	}
	return addresses
}

// askBuild reads /__version at address. The request names localhost, which every
// product answers to, whatever address the connection goes to.
func askBuild(ctx context.Context, address, pin string) (buildinfo.Info, error) {
	var build buildinfo.Info
	client := &http.Client{
		Timeout: healthRequest,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return new(net.Dialer).DialContext(ctx, network, address)
			},
			TLSClientConfig: httpserver.PinnedClientConfig(pin),
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return build, err
	}
	target := "https://" + net.JoinHostPort("localhost", port) + buildinfo.Path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		return build, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return build, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return build, fmt.Errorf("%s answered %s", buildinfo.Path, resp.Status)
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, maxBuildDoc)).Decode(&build); err != nil {
		return build, fmt.Errorf("read %s: %w", buildinfo.Path, err)
	}
	return build, nil
}

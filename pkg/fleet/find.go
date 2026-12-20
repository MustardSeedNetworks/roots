// SPDX-License-Identifier: BUSL-1.1

package fleet

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/buildinfo"
)

// ProbeTimeout bounds each port probe. Every port of a product's window is
// probed at once, so this is also roughly how long a miss takes.
const ProbeTimeout = 300 * time.Millisecond

// maxVersionDoc caps how much of a /__version answer is read. The document is
// a handful of short strings; anything larger is not a product.
const maxVersionDoc = 4 << 10

// ErrNotRunning is returned by [Find] when nothing in the product's window
// answers as that product.
var ErrNotRunning = errors.New("fleet: product is not running")

// ErrUnverified is returned by [Find] when no port answered as the product
// over a verified connection but at least one presented a certificate this
// machine does not trust: most often a product whose CA install-ca has not
// trusted yet. Which product that is cannot be known without trusting the
// connection, so the caller says "not verifiable", not "stopped".
var ErrUnverified = errors.New("fleet: a service in the product's window presented an untrusted certificate")

// Instance is a running product found by [Find].
type Instance struct {
	Product     string `json:"product"`
	DisplayName string `json:"displayName"`
	Port        uint16 `json:"port"`
	Version     string `json:"version"`
}

// newProbeClient verifies the product's certificate against roots, the
// operating system's trust store, where install-ca puts each product's CA.
// That store is readable by every account, unlike the CA file in a product's
// private data directory. No proxy: the target is this machine or the
// interface a request arrived on.
func newProbeClient(roots *x509.CertPool) *http.Client {
	return &http.Client{
		Timeout: ProbeTimeout,
		Transport: &http.Transport{
			Proxy:             nil,
			DisableKeepAlives: true,
			TLSClientConfig: &tls.Config{
				MinVersion: tls.VersionTLS12,
				RootCAs:    roots,
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// Find probes https://host:port/__version over every port in product's window
// concurrently and returns the lowest port whose answer names product, over a
// connection verified against the system trust store. It returns
// [ErrUnverified] when only untrusted certificates answered and
// [ErrNotRunning] when nothing did. host
// must be "localhost" or an IP literal (the address a request arrived on);
// Find never probes a port outside the fleet table, so a caller cannot turn it
// into a request to an arbitrary service.
func Find(ctx context.Context, product, host string) (Instance, error) {
	p, ok := Lookup(product)
	if !ok {
		return Instance{}, fmt.Errorf("fleet: unknown product %q", product)
	}
	if err := checkHost(host); err != nil {
		return Instance{}, err
	}
	roots, err := systemRoots()
	if err != nil {
		return Instance{}, err
	}
	return find(ctx, newProbeClient(roots), host, p, p.Ports())
}

func checkHost(host string) error {
	_, err := hostAddr(host)
	return err
}

// hostAddr is the address a probe connects to: an IP literal, or IPv4
// loopback for "localhost", where every product's default listener answers.
func hostAddr(host string) (netip.Addr, error) {
	if host == "localhost" {
		return netip.AddrFrom4([4]byte{127, 0, 0, 1}), nil
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || addr.Zone() != "" {
		return netip.Addr{}, fmt.Errorf("fleet: host %q is not localhost or an IP address", host)
	}
	return addr, nil
}

func find(ctx context.Context, client *http.Client, host string, p Product, ports []uint16) (Instance, error) {
	found := make([]Instance, len(ports))
	untrusted := make([]bool, len(ports))
	var wg sync.WaitGroup
	for i, port := range ports {
		wg.Go(func() {
			doc, err := probe(ctx, client, host, port)
			var verifyErr *tls.CertificateVerificationError
			switch {
			case errors.As(err, &verifyErr):
				untrusted[i] = true
			case err == nil && doc.Product == p.Name:
				found[i] = Instance{Product: p.Name, DisplayName: p.DisplayName, Port: port, Version: doc.Version}
			}
		})
	}
	wg.Wait()

	for _, inst := range found {
		if inst.Port != 0 {
			return inst, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return Instance{}, fmt.Errorf("fleet: find %s: %w", p.Name, err)
	}
	if slices.Contains(untrusted, true) {
		return Instance{}, ErrUnverified
	}
	return Instance{}, ErrNotRunning
}

func probe(ctx context.Context, client *http.Client, host string, port uint16) (buildinfo.Info, error) {
	addr, err := hostAddr(host)
	if err != nil {
		return buildinfo.Info{}, err
	}
	target := url.URL{Scheme: "https", Host: netip.AddrPortFrom(addr, port).String(), Path: buildinfo.Path}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return buildinfo.Info{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return buildinfo.Info{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return buildinfo.Info{}, fmt.Errorf("status %d", resp.StatusCode)
	}
	var doc buildinfo.Info
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxVersionDoc)).Decode(&doc); err != nil {
		return buildinfo.Info{}, err
	}
	if doc.Version == "" {
		doc.Version = buildinfo.Unknown
	}
	return doc, nil
}

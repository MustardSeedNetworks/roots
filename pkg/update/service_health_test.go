// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/buildinfo"
	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
	"github.com/MustardSeedNetworks/roots/pkg/instance"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// ownAddresses are the addresses of this host that are not loopback, one of each
// family where it has them.
func ownAddresses(t *testing.T) []string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	var v4, v6 string
	for _, addr := range addrs {
		prefix, parseErr := netip.ParsePrefix(addr.String())
		switch ip := prefix.Addr(); {
		case parseErr != nil || ip.IsLoopback() || ip.IsLinkLocalUnicast():
		case ip.Is4():
			v4 = ip.String()
		default:
			v6 = ip.String()
		}
	}
	return []string{v4, v6}
}

// serveBuild serves /__version on host and publishes it in a lock, as a product
// does. The certificate names neither the address nor localhost.
func serveBuild(t *testing.T, host string, build buildinfo.Info) (lockDir, certPath string) {
	t.Helper()
	cert, err := httpserver.SelfSignedCertificate(httpserver.CertOptions{DNSNames: []string{"elsewhere.example"}})
	if err != nil {
		t.Fatal(err)
	}
	listens := serveOn(t, net.JoinHostPort(host, "0"), cert, build)

	lockDir = t.TempDir()
	certPath = filepath.Join(lockDir, httpserver.DefaultCertFileName)
	var chain []byte
	for _, der := range cert.Certificate {
		chain = append(chain, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	if err = os.WriteFile(certPath, chain, 0o600); err != nil {
		t.Fatal(err)
	}
	lock, err := instance.Acquire(lockDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Release() })
	if err = lock.Publish(listens, httpserver.FingerprintChain(cert.Certificate)); err != nil {
		t.Fatal(err)
	}
	return lockDir, certPath
}

func serveOn(t *testing.T, address string, cert tls.Certificate, build buildinfo.Info) netip.AddrPort {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", address)
	if err != nil {
		t.Skipf("listen on %s: %v", address, err)
	}
	server := httptest.NewUnstartedServer(buildinfo.Handler(func() buildinfo.Info { return build }, nil))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	_ = server.Listener.Close()
	server.Listener = ln
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}
	server.StartTLS()
	t.Cleanup(server.Close)

	// A desktop firewall may hold connections to a test program, on every address
	// but loopback.
	dialer := tls.Dialer{NetDialer: &net.Dialer{Timeout: time.Second}, Config: &tls.Config{
		MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, // #nosec G402 -- only whether anyone gets through
	}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	conn, err := dialer.DialContext(ctx, "tcp", ln.Addr().String())
	if err != nil {
		t.Skipf("this host lets nobody through to %s: %v", ln.Addr(), err)
	}
	_ = conn.Close()
	return ln.Addr().(*net.TCPAddr).AddrPort()
}

func at(path string) func() (string, error) {
	return func() (string, error) { return httpserver.FingerprintFile(path) }
}

func TestServiceHealthAsksWhereTheServiceListens(t *testing.T) {
	build := buildinfo.Info{Product: "widget", Version: "v2.0.0", UIBuildHash: "h"}
	own := ownAddresses(t)
	for name, host := range map[string]string{
		"every address": "", "every IPv4 address": "0.0.0.0", "loopback": "127.0.0.1", "IPv6 loopback": "::1",
		"an IPv4 address of its own": own[0], "an IPv6 address of its own": own[1],
	} {
		t.Run(name, func(t *testing.T) {
			if host == "" && name != "every address" {
				t.Skip("this host has none")
			}
			lockDir, cert := serveBuild(t, host, build)
			health := update.ServiceHealth(lockDir, at(cert))
			if err := health(t.Context(), "2.0.0"); err != nil {
				t.Errorf("health = %v, want nil", err)
			}
			if err := health(t.Context(), "2.0.1"); err == nil || !strings.Contains(err.Error(), `reports version "v2.0.0"`) {
				t.Errorf("another version: %v", err)
			}
		})
	}
}

func TestServiceHealthRefusesWhatIsNotTheRelease(t *testing.T) {
	good := buildinfo.Info{Version: "v2.0.0", UIBuildHash: "h"}
	t.Run("no web UI", func(t *testing.T) {
		lockDir, cert := serveBuild(t, "127.0.0.1", buildinfo.Info{Version: "v2.0.0", UIBuildHash: buildinfo.Unknown})
		if err := update.ServiceHealth(lockDir, at(cert))(t.Context(), "2.0.0"); err == nil || !strings.Contains(err.Error(), "web UI") {
			t.Errorf("a build without its web UI: %v", err)
		}
	})
	t.Run("another certificate", func(t *testing.T) {
		lockDir, _ := serveBuild(t, "127.0.0.1", good)
		publishNoCertificate(t, lockDir)
		_, other := serveBuild(t, "127.0.0.1", good)
		if err := update.ServiceHealth(lockDir, at(other))(t.Context(), "2.0.0"); !errors.Is(err, httpserver.ErrPinMismatch) {
			t.Errorf("a service with another certificate: %v", err)
		}
	})
	t.Run("no certificate", func(t *testing.T) {
		lockDir, cert := serveBuild(t, "127.0.0.1", good)
		publishNoCertificate(t, lockDir)
		if err := update.ServiceHealth(lockDir, at(cert+".missing"))(t.Context(), "2.0.0"); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("no certificate: %v", err)
		}
	})
	t.Run("not running", func(t *testing.T) {
		if err := update.ServiceHealth(t.TempDir(), at(""))(t.Context(), "2.0.0"); err == nil || !strings.Contains(err.Error(), "not serving") {
			t.Errorf("a service that does not run: %v", err)
		}
	})
}

// A crash leaves the record behind. It must not count as a service that runs, or
// as one that is still starting.
func TestServiceHealthIgnoresWhatAGoneHolderWrote(t *testing.T) {
	for name, tc := range map[string]struct{ step, says string }{
		"where it listened": {says: "ask the service"},
		"its last step":     {step: "updating the database", says: "not serving"},
	} {
		t.Run(name, func(t *testing.T) {
			lockDir := t.TempDir()
			lock, err := instance.Acquire(lockDir)
			if err != nil {
				t.Fatal(err)
			}
			ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			if tc.step != "" {
				err = lock.SetStarting(tc.step)
			} else {
				err = lock.Publish(ln.Addr().(*net.TCPAddr).AddrPort(), "AA:BB")
			}
			if err = errors.Join(err, ln.Close(), lock.Release()); err != nil {
				t.Fatal(err)
			}
			err = update.ServiceHealth(lockDir, at(""))(t.Context(), "2.0.0")
			if err == nil || !strings.Contains(err.Error(), tc.says) {
				t.Errorf("health = %v, want it to say %q", err, tc.says)
			}
			if _, starting := errors.AsType[*update.StartingError](err); starting {
				t.Errorf("a holder that is gone counts as starting: %v", err)
			}
		})
	}
}

// elsewhere is the first of the documentation addresses that this host does not
// have: a lab may use one.
func elsewhere(t *testing.T, addrs ...string) netip.Addr {
	t.Helper()
	own, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range addrs {
		if !slices.ContainsFunc(own, func(a net.Addr) bool { return strings.HasPrefix(a.String(), addr+"/") }) {
			return netip.MustParseAddr(addr)
		}
	}
	t.Fatalf("this host has all of %v", addrs)
	return netip.Addr{}
}

// The service's account writes the lock, and root dials what it says.
func TestServiceHealthAsksOnlyThisHost(t *testing.T) {
	devices, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	refused := map[string]string{
		"another host":              netip.AddrPortFrom(elsewhere(t, "192.0.2.1", "198.51.100.1", "203.0.113.1"), 443).String(),
		"another host, IPv6":        netip.AddrPortFrom(elsewhere(t, "2001:db8::7", "2001:db8:1::7", "3fff::7"), 443).String(),
		"an interface that is none": "[fe80::1%nonesuch0]:443",
	}
	for _, device := range devices {
		addrs, addrErr := device.Addrs()
		if addrErr != nil {
			t.Fatal(addrErr)
		}
		for _, addr := range addrs {
			prefix, parseErr := netip.ParsePrefix(addr.String())
			if parseErr != nil || !prefix.Addr().Is6() || prefix.Addr().IsLoopback() || prefix.Addr().IsLinkLocalUnicast() {
				continue
			}
			for _, other := range devices {
				if other.Flags&net.FlagLoopback != 0 {
					refused["the zone of another interface"] = "[" + prefix.Addr().String() + "%" + other.Name + "]:443"
				}
			}
		}
	}
	for name, published := range refused {
		t.Run(name, func(t *testing.T) {
			lockDir := t.TempDir()
			lock, lockErr := instance.Acquire(lockDir)
			if lockErr != nil {
				t.Fatal(lockErr)
			}
			t.Cleanup(func() { _ = lock.Release() })
			if lockErr = lock.Publish(netip.MustParseAddrPort(published), ""); lockErr != nil {
				t.Fatal(lockErr)
			}
			health := update.ServiceHealth(lockDir, func() (string, error) {
				t.Error("it went on to the certificate")
				return "", errors.New("unused")
			})
			if healthErr := health(t.Context(), "2.0.0"); healthErr == nil || !strings.Contains(healthErr.Error(), "published") {
				t.Errorf("health = %v, want the address refused", healthErr)
			}
		})
	}
	for _, port := range []int{-1, 65536} {
		lockDir := t.TempDir()
		lock, lockErr := instance.Acquire(lockDir)
		if lockErr != nil {
			t.Fatal(lockErr)
		}
		writeRecord(t, lockDir, `{"pid":1,"port":`+strconv.Itoa(port)+`}`)
		if healthErr := update.ServiceHealth(lockDir, at(""))(t.Context(), "2.0.0"); healthErr == nil ||
			!strings.Contains(healthErr.Error(), "which is none") {
			t.Errorf("port %d: health = %v, want it refused", port, healthErr)
		}
		if lockErr = lock.Release(); lockErr != nil {
			t.Fatal(lockErr)
		}
	}
}

// An administrator can give the service a certificate by a setting that the
// updater does not have, so what the service says goes before what is on the disk.
func TestServiceHealthTakesTheCertificateFromTheService(t *testing.T) {
	build := buildinfo.Info{Version: "v2.0.0", UIBuildHash: "h"}
	lockDir, _ := serveBuild(t, "127.0.0.1", build)
	_, other := serveBuild(t, "127.0.0.1", build)
	if err := update.ServiceHealth(lockDir, at(other))(t.Context(), "2.0.0"); err != nil {
		t.Errorf("health = %v, want nil", err)
	}
}

// publishNoCertificate leaves the record as a release does that does not say
// which certificate it serves.
func publishNoCertificate(t *testing.T, lockDir string) {
	t.Helper()
	holder, held, err := instance.Probe(lockDir)
	if err != nil || !held {
		t.Fatalf("Probe = held %v, %v", held, err)
	}
	writeRecord(t, lockDir, `{"pid":1,"port":`+strconv.Itoa(holder.Port)+`,"a":1}`)
}

// writeRecord writes the block that a release before the address writes.
func writeRecord(t *testing.T, lockDir, block string) {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(lockDir, instance.LockFileName), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteAt([]byte(fmt.Sprintf("%-64s", block)), 0); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
}

// A rollback may go back to a release that does not publish its address, on a
// host where it has one of its own.
func TestServiceHealthFindsAReleaseThatPublishesNoAddress(t *testing.T) {
	for _, host := range append(ownAddresses(t), "127.0.0.1") {
		if host == "" {
			continue
		}
		t.Run(host, func(t *testing.T) {
			lockDir, cert := serveBuild(t, host, buildinfo.Info{Version: "v2.0.0", UIBuildHash: "h"})
			holder, _, err := instance.Probe(lockDir)
			if err != nil {
				t.Fatal(err)
			}
			writeRecord(t, lockDir, `{"pid":1,"port":`+strconv.Itoa(holder.Port)+`}`)
			if err = update.ServiceHealth(lockDir, at(cert))(t.Context(), "2.0.0"); err != nil {
				t.Errorf("health = %v, want nil", err)
			}
		})
	}
}

// Another copy of the product, with the same certificate, may answer at another
// address of this host. It says nothing about the release in question.
func TestServiceHealthIsNotMisledByAnotherCopy(t *testing.T) {
	own := ownAddresses(t)[0]
	if own == "" {
		t.Skip("this host has no address of its own")
	}
	cert, err := httpserver.SelfSignedCertificate(httpserver.CertOptions{})
	if err != nil {
		t.Fatal(err)
	}
	other := serveOn(t, "127.0.0.1:0", cert, buildinfo.Info{Version: "v1.0.0", UIBuildHash: "h"})
	port := strconv.Itoa(int(other.Port()))
	serveOn(t, net.JoinHostPort(own, port), cert, buildinfo.Info{Version: "v2.0.0", UIBuildHash: "h"})

	lockDir := t.TempDir()
	lock, err := instance.Acquire(lockDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Release() })
	writeRecord(t, lockDir, `{"pid":1,"port":`+port+`}`)
	health := update.ServiceHealth(lockDir, func() (string, error) {
		return httpserver.FingerprintChain(cert.Certificate), nil
	})
	if err = health(t.Context(), "2.0.0"); err != nil {
		t.Errorf("health = %v, want nil", err)
	}
	err = health(t.Context(), "3.0.0")
	if err == nil || !strings.Contains(err.Error(), `"v1.0.0"`) || !strings.Contains(err.Error(), `"v2.0.0"`) {
		t.Errorf("health = %v, want what both of them said", err)
	}
}

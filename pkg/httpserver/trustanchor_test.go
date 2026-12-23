// SPDX-License-Identifier: BUSL-1.1

package httpserver_test

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"net"
	"slices"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

// generated is the authority SelfSignedCertificate makes for opts, parsed.
func generated(t *testing.T, opts httpserver.CertOptions) *x509.Certificate {
	t.Helper()
	pair, err := httpserver.SelfSignedCertificate(opts)
	if err != nil {
		t.Fatal(err)
	}
	_, authority := chain(t, pair)
	return authority
}

func TestCheckTrustAnchor(t *testing.T) {
	t.Parallel()
	opts := httpserver.CertOptions{CommonName: "trellisd", DNSNames: []string{"localhost", "surveyor.local"}}
	mutate := func(f func(c *x509.Certificate)) *x509.Certificate {
		c := *generated(t, opts)
		f(&c)
		return &c
	}
	// combined is the single certificate earlier releases generated: its own
	// authority, naming what it permits.
	combined := func(f func(c *x509.Certificate)) *x509.Certificate {
		return mutate(func(c *x509.Certificate) {
			c.KeyUsage |= x509.KeyUsageDigitalSignature
			c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
			c.DNSNames = slices.Clone(c.PermittedDNSDomains)
			for _, r := range c.PermittedIPRanges {
				c.IPAddresses = append(c.IPAddresses, r.IP)
			}
			f(c)
		})
	}
	wideIP := &net.IPNet{IP: net.IPv4(10, 0, 0, 0).To4(), Mask: net.CIDRMask(8, 32)}
	tests := []struct {
		name     string
		cert     *x509.Certificate
		shapeOK  bool
		anchorOK bool
		why      string
	}{
		{"what this package generates", generated(t, opts), true, true, ""},
		{"generated under another hostname", generated(t, httpserver.CertOptions{
			CommonName: "trellisd", DNSNames: []string{"localhost", "old-name.local"},
		}), true, false, "still the product's own for removal; not this host's to trust"},
		{"an earlier release's single certificate", combined(func(*x509.Certificate) {}), true, true, "it stays in use until it is replaced"},
		{"an authority that may also sign CRLs", mutate(func(c *x509.Certificate) { c.KeyUsage |= x509.KeyUsageCRLSign }), false, false, ""},
		{"a server certificate", mutate(func(c *x509.Certificate) {
			c.IsCA, c.KeyUsage = false, x509.KeyUsageDigitalSignature
		}), false, false, "only the generated authority is ever trusted"},
		{"an X.509 v1 certificate", mutate(func(c *x509.Certificate) { c.Version = 1 }), false, false, ""},
		{"no basic constraints", mutate(func(c *x509.Certificate) { c.BasicConstraintsValid = false }), false, false, ""},
		{"a Netscape cert type extension", mutate(func(c *x509.Certificate) {
			c.Extensions = append(slices.Clone(c.Extensions), pkix.Extension{
				Id: asn1.ObjectIdentifier{2, 16, 840, 1, 113730, 1, 1}, Value: []byte{0x03, 0x02, 0x00, 0x04},
			})
		}), false, false, ""},
		{"wrong common name", mutate(func(c *x509.Certificate) { c.Subject.CommonName = "trellis" }), false, false, ""},
		{"permits another site", mutate(func(c *x509.Certificate) {
			c.PermittedDNSDomains = append(slices.Clone(c.PermittedDNSDomains), "bank.example")
		}), true, false, "the shape holds, but the names are not this host's"},
		{"an extra SAN, unconstrained", combined(func(c *x509.Certificate) {
			c.DNSNames = append(slices.Clone(c.DNSNames), "bank.example")
		}), false, false, ""},
		{"a non-loopback IP SAN, unconstrained", combined(func(c *x509.Certificate) {
			c.IPAddresses = append(slices.Clone(c.IPAddresses), net.IPv4(10, 0, 0, 1))
		}), false, false, ""},
		{"permits another address", mutate(func(c *x509.Certificate) {
			c.PermittedIPRanges = append(slices.Clone(c.PermittedIPRanges), &net.IPNet{IP: net.IPv4(10, 0, 0, 1).To4(), Mask: net.CIDRMask(32, 32)})
		}), true, false, "the shape holds, but this host did not ask for that address"},
		{"generated for another bind address", generated(t, httpserver.CertOptions{
			CommonName: "trellisd", DNSNames: opts.DNSNames, IPAddresses: []net.IP{net.IPv4(192, 0, 2, 10)},
		}), true, false, "still the product's own for removal; not this host's to trust"},
		{"no IPv6 loopback", mutate(func(c *x509.Certificate) {
			c.PermittedIPRanges = c.PermittedIPRanges[:1:1]
		}), false, false, ""},
		{"a client-auth key usage", mutate(func(c *x509.Certificate) {
			c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}
		}), false, false, ""},
		{"another product's", mutate(func(c *x509.Certificate) { c.Subject.CommonName = "seed" }), false, false, ""},
		{"unconstrained", mutate(func(c *x509.Certificate) { c.PermittedDNSDomainsCritical = false }), false, false, ""},
		{"any path length", mutate(func(c *x509.Certificate) { c.MaxPathLenZero, c.MaxPathLen = false, -1 }), false, false, ""},
		{"its own certificate permits more than it names", combined(func(c *x509.Certificate) {
			c.PermittedDNSDomains = append([]string{"bank.example"}, c.PermittedDNSDomains...)
		}), false, false, ""},
		{"no DNS constraint", mutate(func(c *x509.Certificate) { c.PermittedDNSDomains = nil }), false, false, ""},
		{"no IP constraint", mutate(func(c *x509.Certificate) { c.PermittedIPRanges = nil }), false, false, ""},
		{"a network range", mutate(func(c *x509.Certificate) {
			c.PermittedIPRanges = append(c.PermittedIPRanges[:1:1], wideIP)
		}), false, false, ""},
		{"a permitted URI", mutate(func(c *x509.Certificate) {
			c.PermittedURIDomains = []string{"bank.example"}
		}), false, false, ""},
		{"an excluded subtree", mutate(func(c *x509.Certificate) { c.ExcludedDNSDomains = []string{"x"} }), false, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shapeErr := httpserver.CheckSelfSignedShape(tt.cert, "trellisd")
			if (shapeErr == nil) != tt.shapeOK || (shapeErr != nil && !errors.Is(shapeErr, httpserver.ErrNotTrustable)) {
				t.Errorf("CheckSelfSignedShape = %v, want ok=%v", shapeErr, tt.shapeOK)
			}
			err := httpserver.CheckTrustAnchor(tt.cert, opts)
			if (err == nil) != tt.anchorOK || (err != nil && !errors.Is(err, httpserver.ErrNotTrustable)) {
				t.Errorf("CheckTrustAnchor = %v, want ok=%v %s", err, tt.anchorOK, tt.why)
			}
		})
	}
}

// A daemon that binds one specific address publishes that address, so the
// certificate it generates for it is this host's own and install-ca trusts it.
func TestCheckTrustAnchorAcceptsTheRequestedBindAddress(t *testing.T) {
	t.Parallel()
	opts := httpserver.CertOptions{CommonName: "stemd", IPAddresses: []net.IP{net.ParseIP("192.0.2.10"), net.ParseIP("2001:db8::10")}}
	if err := httpserver.CheckTrustAnchor(generated(t, opts), opts); err != nil {
		t.Fatalf("CheckTrustAnchor = %v; want the generated certificate trusted", err)
	}
}

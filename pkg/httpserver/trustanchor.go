// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"
)

// ErrNotTrustable marks a certificate that is not safe to make a trusted root:
// anything but exactly the authority [SelfSignedCertificate] generates.
var ErrNotTrustable = errors.New("certificate is not safe to trust as a root")

// generatedExtensions are the only extensions [SelfSignedCertificate] writes:
// key usage, extended key usage, basic constraints, subject alternative name,
// name constraints, and the key identifiers crypto/x509 adds. Anything else
// (a Netscape cert type, a policy, an unknown critical extension) is a
// certificate this package did not make.
var generatedExtensions = []asn1.ObjectIdentifier{
	{2, 5, 29, 15}, // keyUsage
	{2, 5, 29, 37}, // extKeyUsage
	{2, 5, 29, 19}, // basicConstraints
	{2, 5, 29, 17}, // subjectAltName
	{2, 5, 29, 30}, // nameConstraints
	{2, 5, 29, 14}, // subjectKeyIdentifier
	{2, 5, 29, 35}, // authorityKeyIdentifier
}

// Anchor returns the certificate of a served chain, server certificate first,
// that a person trusts and whose fingerprint they compare: the authority
// [SelfSignedCertificate] made for it when the chain carries that, otherwise
// the server certificate itself. An authority counts only if it signed the
// server certificate, since anyone can send a copy of someone else's.
func Anchor(chain []*x509.Certificate) *x509.Certificate {
	for _, authority := range chain[1:] {
		if CheckSelfSignedShape(authority, "") == nil && chain[0].CheckSignatureFrom(authority) == nil {
			return authority
		}
	}
	return chain[0]
}

// CheckSelfSignedShape reports whether cert has the shape of the authority
// [SelfSignedCertificate] generates, whatever host it was generated on: an
// X.509 v3 CA with valid basic constraints and a zero path length; critical
// name constraints whose permitted IP ranges are single hosts that include both
// loopback addresses, with no excluded subtrees and no email or URI
// constraints; a key that signs certificates; no extension outside the set it
// writes; and, when commonName is not empty, that subject.
//
// A certificate that is its own authority, as releases before the two were
// separate made, has the shape too, or its trust could never be removed: its
// key may also sign handshakes, its extended key usage is server
// authentication, and its own names are exactly the permitted ones. Anything
// else wraps [ErrNotTrustable].
//
// It does not compare the names with this host's, so a record of a
// certificate generated under an earlier hostname is still recognised as the
// product's own: use it before removing trust, and [CheckTrustAnchor] before
// adding it.
func CheckSelfSignedShape(cert *x509.Certificate, commonName string) error {
	refuse := func(why string) error { return fmt.Errorf("%w: %s", ErrNotTrustable, why) }
	switch {
	case commonName != "" && cert.Subject.CommonName != commonName:
		return refuse(fmt.Sprintf("its subject is %q, not %q", cert.Subject.CommonName, commonName))
	case cert.Version != 3:
		return refuse(fmt.Sprintf("it is an X.509 v%d certificate, not v3", cert.Version))
	case !cert.BasicConstraintsValid || !cert.IsCA:
		return refuse("it is not a CA with valid basic constraints")
	case !cert.MaxPathLenZero || cert.MaxPathLen != 0:
		return refuse("its path length is not zero")
	case cert.KeyUsage&^x509.KeyUsageDigitalSignature != x509.KeyUsageCertSign:
		return refuse("its key usage is not signing certificates")
	case slices.ContainsFunc(cert.ExtKeyUsage, func(u x509.ExtKeyUsage) bool { return u != x509.ExtKeyUsageServerAuth }) ||
		len(cert.UnknownExtKeyUsage) > 0:
		return refuse("its extended key usage is more than server authentication")
	case !cert.PermittedDNSDomainsCritical:
		return refuse("it has no critical name constraints")
	case len(cert.PermittedDNSDomains) == 0:
		return refuse("it permits every DNS name")
	case !permitsOnlyHosts(cert):
		return refuse("its permitted IP ranges are not single addresses that include both loopback addresses")
	case len(cert.DNSNames)+len(cert.IPAddresses) > 0 &&
		(!sameFold(cert.PermittedDNSDomains, cert.DNSNames) || !sameAddresses(permittedAddresses(cert), cert.IPAddresses)):
		return refuse("its permitted names are not exactly its own names")
	case len(cert.ExcludedDNSDomains)+len(cert.ExcludedIPRanges)+len(cert.ExcludedEmailAddresses)+
		len(cert.ExcludedURIDomains)+len(cert.PermittedEmailAddresses)+len(cert.PermittedURIDomains)+
		len(cert.EmailAddresses)+len(cert.URIs) > 0:
		return refuse("it carries names or constraints of a kind this package never generates")
	}
	for _, ext := range cert.Extensions {
		if !slices.ContainsFunc(generatedExtensions, ext.Id.Equal) {
			return refuse(fmt.Sprintf("it carries extension %s, which this package never writes", ext.Id))
		}
	}
	return nil
}

// CheckTrustAnchor reports whether cert is exactly the authority
// [SelfSignedCertificate] generates for opts on this host: its shape
// ([CheckSelfSignedShape]), opts' common name, permitted DNS names equal to
// opts' names, and permitted IP addresses equal to loopback plus opts'
// addresses. It is the only certificate install-ca makes a trusted root;
// anything else, a server certificate included, wraps [ErrNotTrustable].
func CheckTrustAnchor(cert *x509.Certificate, opts CertOptions) error {
	if err := CheckSelfSignedShape(cert, commonName(opts)); err != nil {
		return err
	}
	if !sameFold(cert.PermittedDNSDomains, names(opts)) {
		return fmt.Errorf("%w: it is for %s, not this host's %s", ErrNotTrustable,
			strings.Join(cert.PermittedDNSDomains, ", "), strings.Join(names(opts), ", "))
	}
	ips, err := ipAddresses(opts)
	if err != nil {
		return err
	}
	if permitted := permittedAddresses(cert); !sameAddresses(permitted, ips) {
		return fmt.Errorf("%w: it is for addresses %v, not this host's %v", ErrNotTrustable, permitted, ips)
	}
	return nil
}

// sameFold reports whether a and b hold the same names, ignoring case and
// order.
func sameFold(a, b []string) bool {
	norm := func(in []string) []string {
		out := make([]string, len(in))
		for i, s := range in {
			out[i] = strings.ToLower(s)
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	return slices.Equal(norm(a), norm(b))
}

// permitsOnlyHosts reports whether every permitted IP range of cert is a
// single address and both loopback addresses are among them.
func permitsOnlyHosts(cert *x509.Certificate) bool {
	for _, r := range cert.PermittedIPRanges {
		if ones, bits := r.Mask.Size(); bits == 0 || ones != bits {
			return false
		}
	}
	permitted := permittedAddresses(cert)
	for _, loopback := range loopbackIPs() {
		if !slices.ContainsFunc(permitted, loopback.Equal) {
			return false
		}
	}
	return true
}

func permittedAddresses(cert *x509.Certificate) []net.IP {
	ips := make([]net.IP, len(cert.PermittedIPRanges))
	for i, r := range cert.PermittedIPRanges {
		ips[i] = r.IP
	}
	return ips
}

// sameAddresses reports whether a and b hold the same addresses, ignoring
// order, repetition and IPv4 encoding.
func sameAddresses(a, b []net.IP) bool {
	set := func(in []net.IP) map[string]bool {
		out := map[string]bool{}
		for _, ip := range in {
			out[ip.To16().String()] = true
		}
		return out
	}
	return maps.Equal(set(a), set(b))
}

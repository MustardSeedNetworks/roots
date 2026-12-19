// SPDX-License-Identifier: BUSL-1.1

package truststore

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

// ErrDownloadFormat: the request named no download form this package makes.
var ErrDownloadFormat = errors.New("truststore: the download format must be macos or crt")

// Download is the product's certificate in the form one browser's operating
// system installs, ready to write. The product owns the route (public, like
// /__version: the certificate is what every TLS handshake already sends), the
// button and the install steps it shows.
type Download struct {
	Body        []byte
	ContentType string
	FileName    string
}

// NewDownload reads the certificate the product serves from certPath and
// returns it as format: "macos" for a configuration profile ([MobileConfig]),
// "crt" for the PEM file Windows and Linux browsers import ([PEM]). product
// names the profile and the file. A certificate other than the one the product
// generated for opts is refused with an error wrapping
// [httpserver.ErrNotTrustable]: an operator's CA-issued certificate is trusted
// through its CA, and making its leaf a root would trust the wrong thing.
func NewDownload(certPath string, opts httpserver.CertOptions, format, product string) (Download, error) {
	if format != "macos" && format != "crt" {
		return Download{}, fmt.Errorf("%w, not %q", ErrDownloadFormat, format)
	}
	cert, err := ValidateCertFile(certPath)
	if err != nil {
		return Download{}, err
	}
	if err = httpserver.CheckTrustAnchor(cert, opts); err != nil {
		return Download{}, err
	}
	base := strings.ToLower(identifierPart(product))
	if format == "macos" {
		return Download{Body: MobileConfig(cert, product), ContentType: MobileConfigContentType, FileName: base + ".mobileconfig"}, nil
	}
	return Download{Body: PEM(cert), ContentType: CertificateContentType, FileName: base + ".crt"}, nil
}

// Write sends d as an attachment that is never cached or sniffed.
func (d Download) Write(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", d.ContentType)
	h.Set("Content-Disposition", `attachment; filename="`+d.FileName+`"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(d.Body)
}

// DownloadRoute is what [DownloadHandler] needs from the product.
type DownloadRoute struct {
	// Product names the profile and the files, and the error text.
	Product string
	// CertPath returns the certificate the daemon serves now; it is called on
	// every request, so a reloaded certificate is the one downloaded.
	CertPath func() string
	// Options are what the daemon generates its certificate from: only that
	// certificate is offered (see [NewDownload]).
	Options httpserver.CertOptions
	// WriteError sends a refusal in the product's error shape. The error is
	// always an *[apierr.Error].
	WriteError func(http.ResponseWriter, *http.Request, error)
	// LogHint is the hint for a certificate the daemon could not read: where
	// the operator finds the cause, such as the service's log command.
	LogHint string
}

// DownloadHandler is the product's Trust this certificate route: the browser
// asks for ?format=macos (a configuration profile) or ?format=crt (Windows and
// Linux), and its own operating system installs it with the person approving
// there. Nothing runs on the daemon's host, so it needs no privilege and works
// from a remote browser. The product mounts it outside sign-in, like
// /__version: the certificate is what every TLS handshake already sends, and
// the warning it clears comes before sign-in.
func DownloadHandler(route DownloadRoute) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d, err := NewDownload(route.CertPath(), route.Options, r.URL.Query().Get("format"), route.Product)
		if err != nil {
			route.WriteError(w, r, downloadError(err, route))
			return
		}
		d.Write(w)
	})
}

func downloadError(err error, route DownloadRoute) *apierr.Error {
	switch {
	case errors.Is(err, ErrDownloadFormat):
		return apierr.Wrap(err, apierr.InvalidInput, "Choose which download you want.",
			"Ask for format=macos (a profile for macOS) or format=crt (a certificate for Windows and Linux).").
			WithField("format")
	case errors.Is(err, httpserver.ErrNotTrustable):
		return apierr.Wrap(err, apierr.Precondition,
			"This "+route.Product+" serves a certificate it did not generate, so there is nothing for this download to trust.",
			"Trust the authority that issued that certificate instead; your browser already does if it is a public one.")
	}
	return apierr.Wrap(err, apierr.Internal, route.Product+" could not read the certificate it serves.", route.LogHint)
}

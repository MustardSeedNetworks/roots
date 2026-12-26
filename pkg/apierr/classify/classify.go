// SPDX-License-Identifier: BUSL-1.1

// Package classify turns an operating-system failure into an actionable
// [apierr.Error]: the class of the failure, what happened in the operator's
// terms, and the next step for the platform the product runs on (the setcap
// command on Linux, root on macOS, an elevated prompt on Windows).
//
// It recognises an error by its chain first (errno values, *fs.PathError,
// *net.OpError, timeouts) and then by its text, because the cgo dataplane and
// packet-capture layers return plain strings that word the same condition
// differently. Promoted from stem's classifyRunCause (ADR-0006).
//
// An error it does not recognise yields nil: the caller decides, and the
// fallback is apierr's internal fault, never the raw text.
package classify

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/MustardSeedNetworks/roots/internal/shellquote"
	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

// Cause classifies err for the running platform. It returns nil when err is
// nil or not an OS condition it knows; an err that already is an
// *apierr.Error is returned as it is.
func Cause(err error) *apierr.Error {
	exe, exeErr := os.Executable()
	if exeErr != nil {
		exe = ""
	}
	return classify(err, runtime.GOOS, exe)
}

type kind int

const (
	kindNone kind = iota
	kindAddrInUse
	kindAddrNotAvail
	kindReadOnly
	kindPermission
	kindNoDevice
	kindUnreachable
	kindRefused
	kindTimeout
	kindNotExist
	numKinds int = iota
)

// The text codes ([apierr.Text]) of the causes this package knows. They start
// with "os_", so they cannot clash with a product's own.
const (
	TextAddressInUse       = "os_address_in_use"
	TextAddressNotAssigned = "os_address_not_assigned"
	TextReadOnly           = "os_read_only"
	// TextAccessDenied is a file or directory the service may not use.
	TextAccessDenied = "os_access_denied"
	// TextNoCapturePrivilege is a network interface the service may not open.
	TextNoCapturePrivilege = "os_no_capture_privilege"
	TextInterfaceMissing   = "os_interface_missing"
	TextNoRoute            = "os_no_route"
	TextConnectionRefused  = "os_connection_refused"
	TextTimeout            = "os_timeout"
	TextNotFound           = "os_not_found"
)

// TextCodes returns every text code [Cause] sets, so a product's test can hold
// its texts against them.
//
// Each comes with the value "os" (linux, darwin or windows), because the next
// step differs by platform, and with "address", "host" and "port" when the
// error names a network address. TextReadOnly, TextAccessDenied and TextNotFound
// also have "path" when the error carries it: only the path that Message already
// names. Every value but "os" can be missing, so a text needs a wording without it.
func TextCodes() []string {
	return []string{
		TextAddressInUse, TextAddressNotAssigned, TextReadOnly, TextAccessDenied, TextNoCapturePrivilege,
		TextInterfaceMissing, TextNoRoute, TextConnectionRefused, TextTimeout, TextNotFound,
	}
}

// textCode is the text code of a cause; a permission refused is one of two.
func textCode(k kind, hasPath bool) string {
	switch k {
	case kindAddrInUse:
		return TextAddressInUse
	case kindAddrNotAvail:
		return TextAddressNotAssigned
	case kindReadOnly:
		return TextReadOnly
	case kindPermission:
		if hasPath {
			return TextAccessDenied
		}
		return TextNoCapturePrivilege
	case kindNoDevice:
		return TextInterfaceMissing
	case kindUnreachable:
		return TextNoRoute
	case kindRefused:
		return TextConnectionRefused
	case kindTimeout:
		return TextTimeout
	case kindNotExist:
		return TextNotFound
	case kindNone:
	}
	return ""
}

// textValues are the values of cause k. path counts only where the message names
// it too, and of the addresses only one with a port: a Unix socket's is a path.
func textValues(k kind, goos, addr, path string) apierr.Values {
	values := apierr.Values{"os": goos}
	if path != "" && (k == kindReadOnly || k == kindPermission || k == kindNotExist) {
		values["path"] = path
	}
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		return values
	}
	if _, err = netip.ParseAddr(h); err != nil && h != "" {
		return values
	}
	values["address"], values["port"] = addr, p
	if h != "" {
		values["host"] = h
	}
	return values
}

// classify is Cause with the platform and binary as inputs, so every
// platform's hints are testable on any host.
func classify(err error, goos, exe string) *apierr.Error {
	if err == nil {
		return nil
	}
	if e, ok := apierr.As(err); ok {
		return e
	}
	var pathErr *fs.PathError
	hasPath := errors.As(err, &pathErr) && pathErr.Path != ""
	addr := opAddr(err)
	path := pathOf(pathErr, hasPath)
	k := kindOf(err)
	e := describe(err, k, hintsFor(goos, exe), addr, path)
	if e == nil {
		return nil
	}
	return e.WithText(textCode(k, hasPath), textValues(k, goos, addr, path))
}

// describe words the cause k of err in English, or returns nil for one it
// cannot: none, or something missing that has no path to name.
func describe(err error, k kind, h hints, addr, path string) *apierr.Error {
	switch k {
	case kindAddrInUse:
		return apierr.Wrap(err, apierr.AddressConflict,
			subject("address", addr)+" is already in use by another process.",
			h.portOwner(port(addr)))
	case kindAddrNotAvail:
		return apierr.Wrap(err, apierr.Precondition,
			subject("address", addr)+" is not assigned to any interface on this host.",
			h.listAddresses)
	case kindReadOnly:
		return apierr.Wrap(err, apierr.Precondition,
			subject("location", path)+" is on a read-only file system.",
			"Choose a writable location, or remount the file system read-write.")
	case kindPermission:
		if path != "" {
			return apierr.Wrap(err, apierr.PermissionDenied,
				fmt.Sprintf("The service cannot access %s: permission denied.", path),
				h.pathAccess(path))
		}
		return apierr.Wrap(err, apierr.PermissionDenied,
			"The service does not have the privilege to open the network interface.",
			h.rawSocket)
	case kindNoDevice:
		return apierr.Wrap(err, apierr.InterfaceNotFound,
			"The network interface does not exist on this host.",
			h.listInterfaces)
	case kindRefused:
		return apierr.Wrap(err, apierr.Unreachable,
			subject("peer", addr)+" refused the connection.",
			"Check that the service on the peer is running and listening on that port.")
	case kindUnreachable:
		return apierr.Wrap(err, apierr.Unreachable,
			"There is no route to "+orDefault(host(addr), "the peer")+".",
			h.route(host(addr)))
	case kindTimeout:
		return apierr.Wrap(err, apierr.Unreachable,
			subject("peer", addr)+" did not answer in time.",
			"Check that the peer is up and that no firewall drops the traffic, then retry.")
	case kindNotExist:
		if path != "" {
			return apierr.Wrap(err, apierr.NotFound,
				path+" does not exist.",
				"Check the path, or create the file or directory it names.")
		}
	case kindNone:
	}
	return nil
}

func kindOf(err error) kind {
	if k := kindOfErrno(err); k != kindNone {
		return k
	}
	var netErr net.Error
	if errors.Is(err, os.ErrDeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return kindTimeout
	}
	if errors.Is(err, fs.ErrPermission) {
		return kindPermission
	}
	if k := kindOfText(strings.ToLower(err.Error())); k != kindNone {
		return k
	}
	if errors.Is(err, fs.ErrNotExist) {
		return kindNotExist
	}
	return kindNone
}

// kindOfText matches the wording of the layers that return strings, in the
// order that keeps one condition from reading as another ("no such device"
// before the generic "not found").
func kindOfText(msg string) kind {
	has := func(subs ...string) bool {
		for _, s := range subs {
			if strings.Contains(msg, s) {
				return true
			}
		}
		return false
	}
	switch {
	case has("address already in use", "address in use", "device or resource busy",
		"only one usage of each socket address"):
		return kindAddrInUse
	case has("cannot assign requested address", "requested address is not valid"):
		return kindAddrNotAvail
	case has("read-only file system"):
		return kindReadOnly
	case has("operation not permitted", "permission denied", "not permitted", "access is denied",
		"you don't have permission"):
		return kindPermission
	case has("no such device", "no such network interface", "no such interface", "interface not found",
		"unknown interface"):
		return kindNoDevice
	case has("connection refused", "actively refused"):
		return kindRefused
	case has("no route to host", "network is unreachable", "host is unreachable", "unreachable network"):
		return kindUnreachable
	case has("i/o timeout", "timed out", "deadline exceeded"):
		return kindTimeout
	}
	return kindNone
}

func opAddr(err error) string {
	var op *net.OpError
	if !errors.As(err, &op) {
		return ""
	}
	if op.Addr != nil {
		return op.Addr.String()
	}
	if op.Source != nil {
		return op.Source.String()
	}
	return ""
}

func host(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

func port(addr string) string {
	if _, p, err := net.SplitHostPort(addr); err == nil {
		return p
	}
	return ""
}

// subject names the thing a message is about: "Address 0.0.0.0:8443" when the
// error carried it, "The address" when it did not.
func subject(noun, name string) string {
	if name == "" {
		return "The " + noun
	}
	return strings.ToUpper(noun[:1]) + noun[1:] + " " + name
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func pathOf(pe *fs.PathError, ok bool) string {
	if !ok {
		return ""
	}
	return pe.Path
}

// hints holds one platform's next steps.
type hints struct {
	rawSocket      string
	listInterfaces string
	listAddresses  string
	portOwner      func(port string) string
	route          func(host string) string
	pathAccess     func(path string) string
}

func hintsFor(goos, exe string) hints {
	bin := "<path-to-binary>"
	if exe != "" {
		bin = shellquote.Quote(exe)
	}
	switch goos {
	case "windows":
		return hints{
			rawSocket:      "Run it in PowerShell as administrator, and make sure Npcap is installed.",
			listInterfaces: "List the interfaces with `Get-NetAdapter` in PowerShell, then pick one that exists.",
			listAddresses:  "List this host's addresses with `Get-NetIPAddress` in PowerShell, then bind one of them.",
			portOwner: func(p string) string {
				if p == "" {
					return "Find the process holding it with `netstat -ano` and stop it, or choose another port."
				}
				return fmt.Sprintf("Find the process holding it with `netstat -ano | findstr :%s` and stop it, or choose another port.", p)
			},
			route: func(h string) string {
				return fmt.Sprintf("Check the address and the route with `Find-NetRoute -RemoteIPAddress %s` in PowerShell.", orDefault(h, "<address>"))
			},
			pathAccess: func(p string) string {
				return fmt.Sprintf("Grant the service account access to it; check with `icacls \"%s\"`.", p)
			},
		}
	case "darwin":
		command := bin
		if exe != "" {
			command = shellquote.Quote(filepath.Base(exe))
		}
		return hints{
			rawSocket:      fmt.Sprintf("Run it as root: `sudo %s`. Packet capture on macOS needs read/write access to /dev/bpf*.", command),
			listInterfaces: "List the interfaces with `ifconfig -l`, then pick one that exists.",
			listAddresses:  "List this host's addresses with `ifconfig`, then bind one of them.",
			portOwner: func(p string) string {
				if p == "" {
					return "Find the process holding it with `sudo lsof -nP -iTCP -sTCP:LISTEN` and stop it, or choose another port."
				}
				return fmt.Sprintf("Find the process holding it with `sudo lsof -nP -i :%s` and stop it, or choose another port.", p)
			},
			route: func(h string) string {
				return fmt.Sprintf("Check the address and the route with `route -n get %s`.", orDefault(h, "<address>"))
			},
			pathAccess: func(p string) string {
				return fmt.Sprintf("Give the account the service runs as access to it; check with `ls -ld %s`.", shellquote.Quote(p))
			},
		}
	default:
		return hints{
			rawSocket:      fmt.Sprintf("Grant the binary raw-socket access: `sudo setcap cap_net_raw,cap_net_admin+eip %s`, then retry.", bin),
			listInterfaces: "List the interfaces with `ip -br link`, then pick one that exists.",
			listAddresses:  "List this host's addresses with `ip -br addr`, then bind one of them.",
			portOwner: func(p string) string {
				if p == "" {
					return "Find the process holding it with `sudo ss -ltnup` and stop it, or choose another port."
				}
				return fmt.Sprintf("Find the process holding it with `sudo ss -ltnup 'sport = :%s'` and stop it, or choose another port.", p)
			},
			route: func(h string) string {
				return fmt.Sprintf("Check the address and the route with `ip route get %s`.", orDefault(h, "<address>"))
			},
			pathAccess: func(p string) string {
				return fmt.Sprintf("Give the account the service runs as access to it; check with `ls -ld %s`.", shellquote.Quote(p))
			},
		}
	}
}

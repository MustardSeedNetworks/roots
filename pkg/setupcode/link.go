// SPDX-License-Identifier: BUSL-1.1

package setupcode

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// ErrNoLinkCode means the code file holds no code.
var ErrNoLinkCode = errors.New("setupcode: the code file is empty")

// Link is the first-run link an installer prints or opens:
// https://<host>:<port>/setup#code=<code>. The code rides in the fragment,
// which a browser never sends, so it reaches no server log and no Referer;
// the setup page reads it and then clears it. It is the same single-use code
// the page would ask for, so the link dies with it.
func Link(host string, port uint16, code string) string {
	u := url.URL{
		Scheme:   "https",
		Host:     net.JoinHostPort(host, strconv.Itoa(int(port))),
		Path:     "/setup",
		Fragment: "code=" + normalize(code),
	}
	return u.String()
}

// ReadLink reads the outstanding code from path, the file [Manager.Issue]
// wrote, and returns its [Link]. An installer, running as an administrator,
// calls it through the product's CLI so the operator never reads the code.
func ReadLink(path, host string, port uint16) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("setupcode: read code: %w", err)
	}
	code := strings.TrimSpace(string(raw))
	if code == "" {
		return "", ErrNoLinkCode
	}
	return Link(host, port, code), nil
}

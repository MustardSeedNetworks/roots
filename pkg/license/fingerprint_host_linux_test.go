// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

const inOwnHost = "ROOTS_LICENSE_TEST_OWN_HOST"

// TestTheHostMayChange runs again in network and host name namespaces of its own,
// where the interfaces are gone, others come, one gets another address and the
// host another name.
func TestTheHostMayChange(t *testing.T) {
	want, err := generateFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv(inOwnHost) == "" {
		runInOwnHost(t, want.Hash())
		return
	}

	for _, change := range []struct {
		name string
		do   func() error
	}{
		{"no interface but loopback", func() error { return nil }},
		{"an added interface", func() error { return ip(t, "link", "add", "aa0", "address", "02:00:00:00:00:01", "type", "dummy") }},
		{"another address", func() error { return ip(t, "link", "set", "aa0", "address", "02:00:00:00:00:02") }},
		{"a removed interface", func() error { return ip(t, "link", "del", "aa0") }},
		{"another host name", func() error { return unix.Sethostname([]byte("renamed")) }},
	} {
		if err = change.do(); err != nil {
			t.Fatalf("%s: %v", change.name, err)
		}
		got, genErr := generateFingerprint()
		if genErr != nil || got.Hash() != os.Getenv(inOwnHost) {
			t.Errorf("%s: %s, %v; want %s", change.name, got.Hash(), genErr, os.Getenv(inOwnHost))
		}
	}
	if name, _ := os.Hostname(); name != "renamed" {
		t.Errorf("the host is still named %s", name)
	}
	if left, _ := net.Interfaces(); len(left) != 1 {
		t.Errorf("interfaces of the outer host: %v", left)
	}
}

func runInOwnHost(t *testing.T, hash string) {
	t.Helper()
	own := []string{"unshare", "--user", "--map-root-user", "--net", "--uts"}
	// Ubuntu gives a user namespace no rights; its CI runners have sudo.
	const restricted = "/proc/sys/kernel/apparmor_restrict_unprivileged_userns"
	if value, _ := os.ReadFile(restricted); strings.TrimSpace(string(value)) == "1" {
		if err := exec.CommandContext(t.Context(), "sudo", "-n", "true").Run(); err != nil {
			if os.Getenv("CI") != "" {
				t.Fatalf("CI must run this test, and sudo asks for a password: %v", err)
			}
			t.Skip("needs a user namespace with rights, or sudo without a password")
		}
		own = []string{"sudo", "-n", "unshare", "--net", "--uts"}
	}
	own = append(own, "env", inOwnHost+"="+hash, os.Args[0], "-test.run=^TestTheHostMayChange$", "-test.v")
	out, err := exec.CommandContext(t.Context(), own[0], own[1:]...).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)
}

func ip(t *testing.T, args ...string) error {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "ip", args...).CombinedOutput()
	if err != nil {
		t.Logf("ip %v: %s", args, out)
	}
	return err
}

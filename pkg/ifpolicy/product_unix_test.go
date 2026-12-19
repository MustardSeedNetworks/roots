// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package ifpolicy_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/ifpolicy"
)

func TestProductOwnRecordsDirectly(t *testing.T) {
	t.Parallel()
	product := ifpolicy.Product[string]{Codec: ifpolicy.Names{}, Path: "/nonexistent/interfaces"}
	store := product.Own(filepath.Join(t.TempDir(), "interfaces"))
	if !store.Writable() {
		t.Fatal("a file this process owns is not writable")
	}
	outcome, err := store.Approve(t.Context(), "eth0")
	if err != nil || outcome != ifpolicy.Added {
		t.Fatalf("Approve = %q, %v; want added", outcome, err)
	}
	names, err := store.Load()
	if err != nil || !slices.Equal(names, []string{"eth0"}) {
		t.Fatalf("Load = %v, %v; want [eth0]", names, err)
	}
	if outcome, err = store.Remove("eth0"); err != nil || outcome != ifpolicy.Removed {
		t.Fatalf("Remove = %q, %v; want removed", outcome, err)
	}
	if _, err = store.Remove("eth0"); !errors.Is(err, ifpolicy.ErrAbsent) {
		t.Fatalf("second Remove = %v; want ErrAbsent", err)
	}
}

func TestProductInstalledIsTheOperatorsFile(t *testing.T) {
	t.Parallel()
	product := ifpolicy.Product[string]{Codec: ifpolicy.Names{}, Path: "/etc/probe-policy/interfaces"}
	if got := product.Installed().Path(); got != product.Path {
		t.Fatalf("Installed().Path() = %q; want %q", got, product.Path)
	}
}

func TestServeHelperAnswersWhenItCannotRecord(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("as root the helper would look up the service account and serve")
	}
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	helperEnd := os.NewFile(uintptr(fds[0]), "helper")
	daemonEnd := os.NewFile(uintptr(fds[1]), "daemon")
	t.Cleanup(func() { _ = daemonEnd.Close() })
	stdout, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}

	product := ifpolicy.Product[string]{Codec: ifpolicy.Names{}, Path: "/nonexistent/interfaces", ServiceAccount: "probe"}
	_, _, reply, err := product.ServeHelper(helperEnd, stdout)
	if err != nil {
		t.Fatalf("ServeHelper: %v", err)
	}
	if reply.Verdict != ifpolicy.VerdictFailed || !strings.Contains(reply.Message, "must run as root") {
		t.Fatalf("reply = %+v; want a failure naming root", reply)
	}
	answer := make([]byte, 512)
	n, _ := daemonEnd.Read(answer)
	if !strings.Contains(string(answer[:n]), "must run as root") {
		t.Errorf("the daemon read %q; want the failure", answer[:n])
	}
}

func TestServeHelperRefusesANonSocket(t *testing.T) {
	t.Parallel()
	file, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	product := ifpolicy.Product[string]{Codec: ifpolicy.Names{}}
	if _, _, _, err = product.ServeHelper(file, file); err == nil {
		t.Fatal("ServeHelper accepted a file that is not a socket")
	}
}

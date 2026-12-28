// SPDX-License-Identifier: BUSL-1.1

package startsign_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/MustardSeedNetworks/roots/internal/startsign"
	"github.com/MustardSeedNetworks/roots/internal/windowstest"
	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
	"github.com/MustardSeedNetworks/roots/pkg/instance"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/winservice"
)

const (
	nameEnv = "STARTSIGN_TEST_NAME"
	dirEnv  = "STARTSIGN_TEST_DIR"
	// changeName and serveName are files that let the service go on.
	changeName = "change"
	serveName  = "serve"
	working    = "updating the database, step 1 of 2"
	patience   = 30 * time.Second
)

// TestServiceHelper is the service that TestAServiceSaysHowItsStartGoes registers. It
// uses what a product's daemon uses, and nothing of this package.
func TestServiceHelper(t *testing.T) {
	name, dir := os.Getenv(nameEnv), os.Getenv(dirEnv)
	if name == "" {
		t.Skip("run by the service control manager in TestAServiceSaysHowItsStartGoes")
	}
	err := winservice.Service{Name: name}.Run(func() (func(context.Context) error, error) {
		return func(ctx context.Context) error { return serve(ctx, dir) }, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func serve(ctx context.Context, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	lock, err := instance.Acquire(dir)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Release() }()
	if err = lock.SetStarting(working); err != nil {
		return err
	}
	if err = until(ctx, root, changeName, lock.Advance); err != nil {
		return err
	}
	if err = lock.DataChanges(); err != nil {
		return err
	}
	ln, err := httpserver.Listen(ctx, httpserver.Config{
		Addr: "127.0.0.1:0", CertDir: filepath.Join(dir, "certs"), Cert: httpserver.CertOptions{CommonName: "Roots"},
		BeforeServing: func() error { return nil },
	})
	if err != nil {
		return err
	}
	if err = until(ctx, root, serveName, func() {}); err != nil {
		return errors.Join(err, ln.Close())
	}
	serving, err := httpserver.Start(&http.Server{ReadHeaderTimeout: time.Second}, ln)
	if err != nil {
		return err
	}
	<-ctx.Done()
	return serving.Drain(context.WithoutCancel(ctx))
}

// until waits for the file by that name in dir.
func until(ctx context.Context, dir *os.Root, file string, meanwhile func()) error {
	for {
		if _, err := dir.Stat(file); err == nil {
			return nil
		}
		meanwhile()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestAServiceSaysHowItsStartGoes(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs an elevated token to register a service")
	}
	s, dir := testService(t)
	if _, err := s.Install(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Uninstall() })
	if said, err := startsign.Read(s.Name); err != nil || said != (startsign.Sign{}) {
		t.Fatalf("before the start: %+v, %v", said, err)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}

	first := waitFor(t, s.Name, func(said startsign.Sign) bool { return said.Step == working })
	if pid, created := processOf(t, s.Name); first.PID != pid || first.Created != created || first.Serves {
		t.Errorf("said %+v, and the service is process %d from %d", first, pid, created)
	}
	waitFor(t, s.Name, func(said startsign.Sign) bool { return said.Step == working && said.Beat > first.Beat })
	mustNotChange(t, s.Name)

	goOn(t, dir, changeName)
	if by := waitForChange(t, s.Name); by != first.Process {
		t.Errorf("process %+v changed the data, want %+v", by, first.Process)
	}
	if said, err := startsign.Read(s.Name); err != nil || said.Serves {
		t.Errorf("before it serves: %+v, %v", said, err)
	}
	goOn(t, dir, serveName)
	last := waitFor(t, s.Name, func(said startsign.Sign) bool { return said.Serves })
	if last.Process != first.Process || last.Step != "" {
		t.Errorf("said %+v at the end, and %+v at first", last, first)
	}
	nobodyElseWrites(t, "ServiceStart", "ServiceDataChanged")

	if err := s.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if said, err := startsign.Read(s.Name); err != nil || said != (startsign.Sign{}) {
		t.Errorf("after the removal: %+v, %v", said, err)
	}
	mustNotChange(t, s.Name)
}

func testService(t *testing.T) (s winservice.Service, dir string) {
	t.Helper()
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		t.Fatal(err)
	}
	programData, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("RootsStartSignTest%d", os.Getpid())
	dir = filepath.Join(programData, name)
	if err = securedir.Ensure(dir, securedir.Options{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return winservice.Service{
		Name: name, DisplayName: name, Description: "internal/startsign test service",
		Args: []string{"-test.run=^TestServiceHelper$"}, InstallDir: filepath.Dir(exe),
		StartType: winservice.StartManual, Environment: []string{nameEnv + "=" + name, dirEnv + "=" + dir},
	}, dir
}

// waitFor reads what the service says until it is what ok wants.
func waitFor(t *testing.T, name string, ok func(startsign.Sign) bool) startsign.Sign {
	t.Helper()
	for deadline := time.Now().Add(patience); ; time.Sleep(50 * time.Millisecond) {
		said, err := startsign.Read(name)
		if err == nil && ok(said) {
			return said
		}
		if time.Now().After(deadline) {
			t.Fatalf("after %s the service says %+v, %v", patience, said, err)
		}
	}
}

func waitForChange(t *testing.T, name string) startsign.Process {
	t.Helper()
	for deadline := time.Now().Add(patience); ; time.Sleep(50 * time.Millisecond) {
		by, err := startsign.Changed(name)
		if by != (startsign.Process{}) {
			return by
		}
		if time.Now().After(deadline) {
			t.Fatalf("after %s Changed = %+v, %v", patience, by, err)
		}
	}
}

func mustNotChange(t *testing.T, name string) {
	t.Helper()
	if by, err := startsign.Changed(name); err != nil || by != (startsign.Process{}) {
		t.Errorf("Changed = %+v, %v; want nothing", by, err)
	}
}

func goOn(t *testing.T, dir, file string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// processOf is the number and the creation time of the process that the service manager
// has for the service.
func processOf(t *testing.T, name string) (pid int, created int64) {
	t.Helper()
	manager, err := mgr.Connect()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = manager.Disconnect() }()
	service, err := manager.OpenService(name)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	status, err := service.Query()
	if err != nil {
		t.Fatal(err)
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, status.ProcessId)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(process) }()
	if created, err = startsign.Created(process); err != nil {
		t.Fatal(err)
	}
	return int(status.ProcessId), created
}

func nobodyElseWrites(t *testing.T, keys ...string) {
	t.Helper()
	windowstest.AsAnotherUser(t, func() {
		for _, key := range keys {
			opened, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\MustardSeedNetworks\`+key,
				registry.SET_VALUE|registry.WOW64_64KEY)
			if err == nil {
				_ = opened.Close()
			}
			if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				t.Errorf("an ordinary user opens %s for writing: %v", key, err)
			}
		}
	})
}

// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
	"github.com/MustardSeedNetworks/roots/internal/startsign"
	"github.com/MustardSeedNetworks/roots/pkg/winservice"
)

// runProduct is a service that goes through the package that every product uses.
func runProduct(t *testing.T, how string) {
	name, how, _ := strings.Cut(how, ":")
	err := winservice.Service{Name: name}.Run(func() (func(context.Context) error, error) {
		if strings.Contains(how, "changes") {
			if err := startsign.DataChanges(); err != nil {
				return nil, err
			}
		}
		if strings.Contains(how, "refuses") {
			return nil, errors.New("the data folder is not private")
		}
		return func(ctx context.Context) error {
			startsign.Step("updating the database")
			time.Sleep(time.Second)
			startsign.Serves()
			if strings.Contains(how, "ends") {
				time.Sleep(time.Second)
				os.Exit(3)
			}
			<-ctx.Done()
			return nil
		}, nil
	})
	if err != nil {
		t.Error(err)
	}
}

// productTest is the new version's service of an upgrade, at the step before its start.
func productTest(t *testing.T, how string) (p Product) {
	t.Helper()
	name, _ := serviceTest(t, "runs", startAuto)
	t.Cleanup(func() { onHost(t, name, windowsHost.dropStartNote) })
	runStep(t, name, keep)
	remove(t, name)
	register(t, name, startAuto)
	runStep(t, name, write)
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey+name, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(key.SetStringsValue(environment, []string{modeEnv + "=product:" + name + ":" + how}), key.Close()); err != nil {
		t.Fatal(err)
	}
	return Product{Name: "Widget", Version: "2.0.0", Service: name}
}

func stateNow(t *testing.T, name string) (now seen) {
	t.Helper()
	onHost(t, name, func(h windowsHost) (err error) { now, err = h.look(); return err })
	return now
}

func TestARealServiceIsFollowedUntilItServes(t *testing.T) {
	p := productTest(t, "serves")
	begun := time.Now()
	if err := startAndFollow(p, t.Output()); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(begun); took > startsign.Silence/2 {
		t.Errorf("the installer waited %s for a service that serves after a second", took)
	}
	now := stateNow(t, p.Service)
	if !now.Running || !now.Sign.Serves || now.Sign.PID != now.PID {
		t.Errorf("after the start: %+v", now)
	}
	if err := errors.Join(checkStarted(p, t.Output()), reportStart(p, t.Output())); err != nil {
		t.Error(err)
	}
	if err := onService(stopStarted)(p, t.Output()); err != nil || !stateNow(t, p.Service).Stopped {
		t.Errorf("stopStarted = %v, and the service is %+v", err, stateNow(t, p.Service))
	}
}

func TestARealServiceThatRefusesSaysWhy(t *testing.T) {
	p := productTest(t, "refuses")
	err := startAndFollow(p, t.Output())
	if err == nil || !strings.Contains(err.Error(), "the data folder is not private") {
		t.Errorf("startAndFollow = %v, want the service's own reason", err)
	}
	if err = reportStart(p, t.Output()); err != nil {
		t.Errorf("there is nothing to report, as Windows undoes the installation: %v", err)
	}
}

func TestARealServiceThatChangedItsDataStays(t *testing.T) {
	for how, late := range map[string]bool{"changes refuses": false, "changes ends": true} {
		t.Run(how, func(t *testing.T) {
			p := productTest(t, how)
			var said strings.Builder
			if err := startAndFollow(p, &said); err != nil {
				t.Fatal(err)
			}
			if late {
				time.Sleep(3 * time.Second)
				if err := checkStarted(p, &said); err != nil {
					t.Fatal(err)
				}
			}
			if !strings.Contains(said.String(), "The new version stays installed") {
				t.Errorf("said %q", said.String())
			}
			if err := reportStart(p, t.Output()); err == nil {
				t.Error("the installer ends as if all were well")
			}
			if changed, err := keptsettings.DataChanged(p.Service); err != nil || !changed {
				t.Errorf("DataChanged = %t, %v", changed, err)
			}
		})
	}
}

func TestARealServiceThatEndsAfterItServed(t *testing.T) {
	p := productTest(t, "ends")
	if err := startAndFollow(p, t.Output()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	if err := checkStarted(p, t.Output()); err == nil {
		t.Error("nobody noticed that the process has ended")
	}
	// The recovery is still held back, so that no restart comes while Windows undoes this.
	onHost(t, p.Service, func(h windowsHost) error {
		actions, err := h.svc.RecoveryActions()
		if len(actions) != 0 {
			t.Errorf("Windows would start it again: %+v", actions)
		}
		return err
	})
}

func TestARealServiceThatWasStoppedIsNotStarted(t *testing.T) {
	for name, start := range starts {
		t.Run(name, func(t *testing.T) {
			service, _ := serviceTest(t, "runs", start)
			onHost(t, service, windowsHost.stop)
			before := stateOf(t, service)
			runStep(t, service, keep)
			remove(t, service)
			register(t, service, startAuto)
			runStep(t, service, write)
			p := Product{Name: "Widget", Version: "2.0.0", Service: service}
			if err := errors.Join(startAndFollow(p, t.Output()), checkStarted(p, t.Output())); err != nil {
				t.Fatal(err)
			}
			runStep(t, service, settle)
			runStep(t, service, forget)
			if after := stateOf(t, service); !same(before, after) || after.Running {
				t.Errorf("before %+v\nafter %+v", before, after)
			}
			onHost(t, service, func(h windowsHost) error {
				status, err := h.svc.Query()
				if status.State != svc.Stopped {
					t.Errorf("state %d", status.State)
				}
				if config, configErr := h.svc.Config(); configErr != nil || config.StartType != uint32(start) {
					t.Errorf("start type %d, %v; want %d", config.StartType, configErr, start)
				}
				return err
			})
			noNotes(t, service)
		})
	}
}

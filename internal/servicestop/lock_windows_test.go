// SPDX-License-Identifier: BUSL-1.1

package servicestop

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestOnlyOneAtATimeChangesHowAServiceStarts(t *testing.T) {
	name := fmt.Sprintf("RootsLock%d", os.Getpid())
	var inside, met atomic.Int32
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			for range 20 {
				if err := locked(name, func() error {
					if inside.Add(1) != 1 {
						met.Add(1)
					}
					time.Sleep(time.Millisecond)
					inside.Add(-1)
					return nil
				}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	all.Wait()
	if met.Load() != 0 {
		t.Errorf("%d times two were in it", met.Load())
	}
}

// Anybody can make a mutex of that name and keep it.
func TestAMutexOfSomebodyElseStopsNoUpdate(t *testing.T) {
	service := fmt.Sprintf("RootsLockTaken%d", os.Getpid())
	name, err := windows.UTF16PtrFromString(`Global\MustardSeedNetworks-start-` + service)
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	for what, access := range map[string]string{"open": "GA", "closed": "RC"} {
		t.Run(what, func(t *testing.T) {
			descriptor, err := windows.SecurityDescriptorFromString("O:" + user.User.Sid.String() + "D:P(A;;" + access + ";;;WD)")
			if err != nil {
				t.Fatal(err)
			}
			attributes := windows.SecurityAttributes{SecurityDescriptor: descriptor}
			attributes.Length = uint32(unsafe.Sizeof(attributes))
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			taken, err := windows.CreateMutex(&attributes, true, name)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = windows.ReleaseMutex(taken); _ = windows.CloseHandle(taken) }()
			done := make(chan error, 1)
			go func() { done <- locked(service, func() error { return nil }) }()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(5 * time.Second):
				t.Error("it waits for it")
			}
		})
	}
}

// Whoever is ended in the middle must not keep the next one out.
func TestAProgramThatWasEndedDoesNotKeepTheLock(t *testing.T) {
	const takes = "SERVICESTOP_TEST_TAKES"
	if name := os.Getenv(takes); name != "" {
		_ = locked(name, func() error { os.Exit(0); return nil })
		t.Fatal("it did not get the lock")
	}
	name := fmt.Sprintf("RootsLockAbandoned%d", os.Getpid())
	// Or the mutex would go with the program that was ended.
	handle, err := openLock("start-" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), exe, "-test.run=^"+t.Name()+"$")
	child.Env = append(os.Environ(), takes+"="+name)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	event, err := windows.WaitForSingleObject(handle, 0)
	if err != nil || event != windows.WAIT_ABANDONED {
		t.Fatalf("the lock is not one of a program that was ended: %#x, %v", event, err)
	}
	if err = windows.ReleaseMutex(handle); err != nil {
		t.Fatal(err)
	}

	child = exec.CommandContext(t.Context(), exe, "-test.run=^"+t.Name()+"$")
	child.Env = append(os.Environ(), takes+"="+name)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	ran := false
	if err = locked(name, func() error { ran = true; return nil }); err != nil || !ran {
		t.Errorf("after that the lock is not to be had: %v", err)
	}
}

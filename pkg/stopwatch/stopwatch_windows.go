// SPDX-License-Identifier: BUSL-1.1

package stopwatch

import (
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// instant is a reading of the performance counter.
type instant int64

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	// The first reading finds the procedure before it reads, so the search is never
	// part of what is measured.
	procCounter = kernel32.NewProc("QueryPerformanceCounter")
	// The counter's frequency is fixed when Windows starts.
	frequency = sync.OnceValue(func() int64 { return query(kernel32.NewProc("QueryPerformanceFrequency")) })
)

func now() instant { return instant(query(procCounter)) }

func (i instant) since(began instant) time.Duration {
	ticks, perSecond := int64(i-began), frequency()
	// In two parts, as ticks times a second overflows after about 15 minutes.
	return time.Duration(ticks/perSecond)*time.Second +
		time.Duration(ticks%perSecond)*time.Second/time.Duration(perSecond)
}

// query cannot fail on any Windows that Go runs on.
func query(proc *windows.LazyProc) int64 {
	var value int64
	_, _, _ = proc.Call(uintptr(unsafe.Pointer(&value)))
	return value
}

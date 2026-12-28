// SPDX-License-Identifier: BUSL-1.1

// Package instance provides the fleet-shared single-instance lock. A daemon
// takes it on its data directory before it binds anything; a second daemon on
// the same data directory then fails by name instead of starting.
//
// The failure mode this closes is specific. Every product walks +1..+9 when
// its canonical port is busy (seed #69), so a second daemon does not collide
// on the port — it binds a neighbour and opens the same SQLite file and the
// same config underneath the first one. A fallback orphan answering
// /__version during a seed deploy check is how that was found.
//
// The lock is keyed on the data directory, not the port, because the data is
// what must not be shared. Two products on one machine have two data
// directories and never collide.
package instance

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/MustardSeedNetworks/roots/internal/startsign"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/supportbundle"
)

// LockFileName is the lock file's name inside the data directory.
const LockFileName = ".instance.lock"

// recordSize fixes the on-disk record's width so Publish never changes the
// file's length. A reader racing the write then sees the old bytes, the new
// bytes, or a mix of the two at fixed offsets — never a short read of a
// truncated file, and never trailing bytes from a longer previous record.
// JSON ignores the trailing padding.
//
// The address, the step of a start and the certificate's fingerprint each have a
// block of their own behind it. During an update the release that is being
// replaced reads this record, to check the one that replaces it. So a block that
// is there never changes, and something new gets a block at the end. A release
// that does not know a block leaves the old one there when it writes, so the
// first block says which of the others belong to it.
const (
	recordSize      = 64
	addressSize     = 128
	startingSize    = 704
	certificateSize = 128
	blocksSize      = recordSize + addressSize + startingSize + certificateSize
)

const (
	// acquirePatience is how long Acquire tries, and acquirePoll how often.
	acquirePatience = time.Second
	acquirePoll     = 10 * time.Millisecond
	// startingBeat is how often a holder that is starting says so.
	startingBeat = 5 * time.Second
	// maxStep is how much of a step is shown, in characters. Its block holds that
	// many of any kind.
	maxStep = 100
)

// Info is what the holder published about itself. Port and Address are zero
// until the holder has bound its listener and called Publish; PID is 0 when the
// record could not be read (see Probe).
type Info struct {
	PID  int `json:"pid"`
	Port int `json:"port"`
	// Address is the one address the holder listens on, or the unspecified one
	// for every address. It is also zero for a release that does not publish it.
	Address netip.Addr `json:"-"`
	// Certificate is the fingerprint of the certificate the holder served when it
	// published this ([httpserver.Fingerprint]), and empty for a release that does
	// not say. Whoever may write the record can make this up, as well as the
	// answer behind it: it tells copies of a product apart and authenticates none.
	Certificate string `json:"-"`
	// Starting is what the holder is doing before it listens, if it says so.
	Starting Starting `json:"-"`
}

// Starting is a sign of life from a holder that does not listen yet.
type Starting struct {
	// Step is what it is doing, for people: "updating the database, step 3 of 5".
	Step string `json:"step"`
	// Beat grows while the holder gets on with it. Two reads that differ show
	// that it does; the clock of neither side matters.
	Beat int64 `json:"beat"`
}

// String is the step in one line of printable characters.
func (s Starting) String() string {
	shown := []rune(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, s.Step))
	return string(shown[:min(len(shown), maxStep)])
}

// record is the first block.
type record struct {
	Info

	HasAddress     int `json:"a,omitempty"`
	HasStarting    int `json:"s,omitempty"`
	HasCertificate int `json:"c,omitempty"`
}

// Dial is where a program on this host reaches the holder, as host:port:
// loopback, unless the holder listens on one address of its own.
func (i Info) Dial() string {
	address := i.Address
	if !address.IsValid() || address.IsUnspecified() {
		address = netip.AddrFrom4([4]byte{127, 0, 0, 1})
	}
	return net.JoinHostPort(address.String(), strconv.Itoa(i.Port))
}

// Host is the name for the holder in a link that is opened on this host. A
// link-local address needs its interface, which a browser takes in no link, so
// that is localhost as well.
func (i Info) Host() string {
	if !i.Address.IsValid() || i.Address.IsUnspecified() || i.Address.IsLoopback() || i.Address.IsLinkLocalUnicast() {
		return "localhost"
	}
	return i.Address.String()
}

// HeldError reports that another instance holds the data directory. PID and
// Port are 0 when they are not known — the holder writes its record just
// after taking the lock, so a second process can lose that race, and a
// truthful "unknown" beats an invented number.
type HeldError struct {
	Dir  string
	PID  int
	Port int
}

func (e *HeldError) Error() string {
	switch {
	case e.PID != 0 && e.Port != 0:
		return fmt.Sprintf("another instance is already running in %s (pid %d, port %d)", e.Dir, e.PID, e.Port)
	case e.PID != 0:
		return fmt.Sprintf("another instance is already running in %s (pid %d)", e.Dir, e.PID)
	default:
		return fmt.Sprintf("another instance is already running in %s", e.Dir)
	}
}

// Lock is a held single-instance lock. It is safe for concurrent use.
type Lock struct {
	mu       sync.Mutex
	file     *os.File
	dir      string
	released bool
	starting Starting
	stop     chan struct{} // ends the beat, while there is one
	advances atomic.Int64
}

// ErrReleased is returned by Publish after the lock has been released.
var ErrReleased = errors.New("instance lock already released")

// Acquire takes the single-instance lock on dir, creating dir if it does not
// exist, and records this process's PID. It returns a *HeldError if another
// instance holds it, after trying for a second: [Probe] holds the lock for a
// moment, and an update asks with it while the new release starts.
//
// Taken by root on a directory another account owns, the lock file it creates
// is given to that account.
//
// A restore into dir that was cut off is ended before Acquire returns
// ([supportbundle.Recover]). If that fails, so does Acquire: files can be missing
// then, and the caller must not open its data or create any.
//
// Callers take the lock before binding a listener, so the port is not known
// yet; call Publish once it is.
func Acquire(dir string) (*Lock, error) { return acquire(dir, acquirePatience) }

func acquire(dir string, patience time.Duration) (*Lock, error) {
	if mkdirErr := os.MkdirAll(dir, 0o700); mkdirErr != nil {
		return nil, fmt.Errorf("create data directory %s: %w", dir, mkdirErr)
	}

	path := filepath.Join(dir, LockFileName)
	root, rootErr := os.OpenRoot(dir)
	if rootErr != nil {
		return nil, fmt.Errorf("open data directory %s: %w", dir, rootErr)
	}
	defer func() { _ = root.Close() }()
	file, openErr := openLockFile(root, os.O_RDWR|os.O_CREATE)
	if openErr != nil {
		return nil, fmt.Errorf("open instance lock %s: %w", path, openErr)
	}

	locked, lockErr := lockWithin(file, patience)
	if lockErr != nil {
		_ = file.Close()
		return nil, fmt.Errorf("lock %s: %w", path, lockErr)
	}
	if !locked {
		info := readRecord(file)
		_ = file.Close()
		return nil, &HeldError{Dir: dir, PID: info.PID, Port: info.Port}
	}

	lock := &Lock{file: file, dir: dir}
	writeErr := lock.write(Info{PID: os.Getpid()})
	if writeErr == nil {
		writeErr = handToService(root)
	}
	if writeErr == nil {
		writeErr = supportbundle.Recover(dir)
	}
	if writeErr != nil {
		_ = unlock(file)
		_ = file.Close()
		return nil, writeErr
	}
	return lock, nil
}

func lockWithin(file *os.File, patience time.Duration) (bool, error) {
	for deadline := time.Now().Add(patience); ; time.Sleep(acquirePoll) {
		locked, err := tryLock(file)
		if locked || err != nil || !time.Now().Before(deadline) {
			return locked, err
		}
	}
}

// handToService gives a lock file root created to the directory's owner. Root
// takes the lock on the service account's directory to back it up or set it
// up, and the service could not open a file of root's.
func handToService(root *os.Root) error {
	if err := securedir.HandToDirOwner(root, LockFileName); err != nil {
		return fmt.Errorf("give the instance lock to the service account: %w", err)
	}
	return nil
}

// ErrNotLockFile is something else in the lock file's place: a link, a file that
// has a second name, or no regular file.
var ErrNotLockFile = errors.New("it is not a lock file")

const notAFile = "it is a link or not a regular file; remove it and try again"

// openLockFile opens the lock file in the data directory and refuses anything
// else in its place, before a byte is written. The service's account owns the
// directory and root takes the lock there too, so what the name leads to is not
// to be trusted. root keeps the open inside the directory; the rest is judged on
// the file that was opened.
func openLockFile(root *os.Root, flag int) (*os.File, error) {
	file, err := root.OpenFile(LockFileName, flag|openNonblock, 0o600)
	if err != nil {
		// A link that leads out of the directory ends here.
		if info, statErr := root.Lstat(LockFileName); statErr == nil && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: %s: %w", ErrNotLockFile, notAFile, err)
		}
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	listed, err := root.Lstat(LockFileName)
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	names, err := linkCount(file)
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	why := ""
	switch {
	case !opened.Mode().IsRegular() || !os.SameFile(opened, listed) || names == 0:
		why = notAFile
	case names > 1:
		why = securedir.SecondName
	}
	if why != "" {
		return nil, errors.Join(fmt.Errorf("%w: %s", ErrNotLockFile, why), file.Close())
	}
	return file, nil
}

// Publish records where the holder ended up listening and the fingerprint of the
// certificate it serves there. The +1..+9 fallback means that is not known at
// Acquire time and can settle more than once, so Publish is repeatable.
//
// The fingerprint is that of the start. A certificate renewed while the holder
// runs is not in it, so it is for asking a service that has just started, as an
// update does, and never for the certificate that is served now.
func (l *Lock) Publish(addr netip.AddrPort, certificate string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released {
		return ErrReleased
	}
	l.endStarting()
	startsign.Step("")
	return l.write(Info{
		PID: os.Getpid(), Port: int(addr.Port()), Address: addr.Addr().Unmap(), Certificate: certificate,
	})
}

// SetStarting says what the holder is doing before it listens, in up to 100
// printable characters. An update waits for a new release that is busy, such as
// with its database, for as long as it gets on: with each step, and with
// [Lock.Advance] during one. A holder calls it before each step that can take
// long, and for nothing else. On Windows every user of the computer can read the
// step of a service, so it must not have a path or a name in it.
func (l *Lock) SetStarting(step string) error {
	if strings.TrimSpace(step) == "" || step != (Starting{Step: step}).String() {
		return fmt.Errorf("the step %q is empty, not printable or longer than %d characters", step, maxStep)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released {
		return ErrReleased
	}
	l.endStarting()
	l.starting.Step = step
	seen := l.advances.Load()
	if err := l.beat(); err != nil {
		return err
	}
	stop := make(chan struct{})
	l.stop = stop
	go func() {
		tick := time.NewTicker(startingBeat)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			l.mu.Lock()
			if l.stop != stop {
				l.mu.Unlock()
				return
			}
			if now := l.advances.Load(); now != seen {
				seen = now
				_ = l.beat() // the next one may succeed, and silence is noticed
			}
			l.mu.Unlock()
		}
	}()
	return nil
}

// Advance says that the step the holder is at gets on. The work itself calls it,
// as often as it likes, such as for each row. A step that does not call it for as
// long as an update waits for a silent release counts as one that hangs.
func (l *Lock) Advance() { l.advances.Add(1) }

func (l *Lock) beat() error {
	l.starting.Beat++
	startsign.Step(l.starting.Step)
	return l.write(Info{PID: os.Getpid(), Starting: l.starting})
}

// DataChanges says that the holder is about to change its data in a way that the release
// before it may not be able to use, such as with the first step of a database's upgrade. A
// holder calls it after it has copied the data and before it changes them, also for data
// that it makes anew. From then on an installer that waits for the start of a Windows
// service leaves this release in place, also if the start fails. If DataChanges fails, the
// data must stay as they are. Everywhere else it does nothing.
func (l *Lock) DataChanges() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released {
		return ErrReleased
	}
	if err := startsign.DataChanges(); err != nil {
		return fmt.Errorf("record that the data in %s change: %w", l.dir, err)
	}
	return nil
}

func (l *Lock) endStarting() {
	if l.stop != nil {
		close(l.stop)
		l.stop = nil
	}
}

// Release hands the data directory back. It is idempotent.
//
// The lock file is deliberately left behind: unlinking it races a concurrent
// open, which would leave two processes holding locks on two different inodes
// and each believing it is alone. A leftover file is not a holder — see Probe.
func (l *Lock) Release() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released {
		return nil
	}
	l.released = true
	l.endStarting()

	unlockErr := unlock(l.file)
	closeErr := l.file.Close()
	if unlockErr != nil {
		return fmt.Errorf("unlock %s: %w", l.dir, unlockErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close instance lock %s: %w", l.dir, closeErr)
	}
	return nil
}

// Probe reports whether an instance holds dir, and what it published about
// itself. It is what a CLI uses to decide between talking to a running daemon
// and doing the work itself.
//
// Probe never leaves the lock held: on a free directory it takes and drops it
// within the call. Testing the lock is the only way to tell a live holder from
// a file a crashed one left behind — a PID read out of the file is a guess,
// and the operating system already knows the answer.
func Probe(dir string) (Info, bool, error) {
	path := filepath.Join(dir, LockFileName)
	root, rootErr := os.OpenRoot(dir)
	if errors.Is(rootErr, os.ErrNotExist) {
		return Info{}, false, nil
	}
	if rootErr != nil {
		return Info{}, false, fmt.Errorf("open data directory %s: %w", dir, rootErr)
	}
	defer func() { _ = root.Close() }()
	file, openErr := openLockFile(root, os.O_RDWR)
	if openErr != nil {
		if errors.Is(openErr, os.ErrNotExist) && !errors.Is(openErr, ErrNotLockFile) {
			return Info{}, false, nil
		}
		return Info{}, false, fmt.Errorf("open instance lock %s: %w", path, openErr)
	}
	defer func() { _ = file.Close() }()

	locked, lockErr := tryLock(file)
	if lockErr != nil {
		return Info{}, false, fmt.Errorf("probe %s: %w", path, lockErr)
	}
	if locked {
		// The deferred Close drops it again: on both unix and Windows a lock
		// dies with the descriptor that holds it. An explicit unlock here
		// would be unreachable in effect --
		// TestProbeLeavesAFreeDirectoryAcquirableByAnotherProcess is what
		// actually holds this property, and it fails if the Close goes away.
		return Info{}, false, nil
	}
	return readRecord(file), true, nil
}

func (l *Lock) write(info Info) error {
	first, address := record{Info: info}, ""
	if info.Address.IsValid() {
		first.HasAddress, address = 1, info.Address.String()
	}
	var starting []byte
	if info.Starting.Step != "" {
		first.HasStarting = 1
		var err error
		if starting, err = json.Marshal(info.Starting); err != nil {
			return fmt.Errorf("encode what the instance is doing: %w", err)
		}
	}
	if info.Certificate != "" {
		first.HasCertificate = 1
	}
	encoded, marshalErr := json.Marshal(first)
	if marshalErr != nil {
		return fmt.Errorf("encode instance record: %w", marshalErr)
	}
	if len(encoded) > recordSize {
		return fmt.Errorf("instance record is %d bytes, over the %d-byte record", len(encoded), recordSize)
	}
	if len(address) > addressSize {
		return fmt.Errorf("listen address is %d bytes, over the %d-byte block", len(address), addressSize)
	}
	if len(starting) > startingSize {
		return fmt.Errorf("the step is %d bytes, over the %d-byte block", len(starting), startingSize)
	}
	if len(info.Certificate) > certificateSize {
		return fmt.Errorf("certificate fingerprint is %d bytes, over the %d-byte block", len(info.Certificate), certificateSize)
	}

	blocks := bytes.Repeat([]byte{' '}, blocksSize)
	copy(blocks, encoded)
	copy(blocks[recordSize:], address)
	copy(blocks[recordSize+addressSize:], starting)
	copy(blocks[recordSize+addressSize+startingSize:], info.Certificate)

	if _, writeErr := l.file.WriteAt(blocks, 0); writeErr != nil {
		return fmt.Errorf("write instance record in %s: %w", l.dir, writeErr)
	}
	return nil
}

// readRecord is total: an empty, short or half-written record yields a zero
// Info rather than an error. The caller already knows the lock is held; the
// record only adds a name to it.
func readRecord(file *os.File) Info {
	buf := make([]byte, blocksSize)
	n, readErr := file.ReadAt(buf, 0)
	if n == 0 && readErr != nil {
		return Info{}
	}
	var first record
	if unmarshalErr := json.Unmarshal(buf[:min(n, recordSize)], &first); unmarshalErr != nil {
		return Info{}
	}
	if first.HasAddress == 1 && n > recordSize {
		// One that cannot be read is the zero address, as for a release that
		// publishes none.
		first.Address, _ = netip.ParseAddr(string(bytes.TrimSpace(buf[recordSize:min(n, recordSize+addressSize)])))
	}
	if first.HasStarting == 1 && n > recordSize+addressSize {
		// A torn read is no sign, and the next one is.
		var read Starting
		if json.Unmarshal(buf[recordSize+addressSize:min(n, recordSize+addressSize+startingSize)], &read) == nil {
			first.Starting = Starting{Step: read.String(), Beat: read.Beat}
		}
	}
	if first.HasCertificate == 1 && n > recordSize+addressSize+startingSize {
		published := string(bytes.TrimSpace(buf[recordSize+addressSize+startingSize : n]))
		if strings.Trim(published, "0123456789ABCDEF:") == "" {
			first.Certificate = published
		}
	}
	return first.Info
}

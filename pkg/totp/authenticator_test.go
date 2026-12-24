// SPDX-License-Identifier: BUSL-1.1

package totp_test

import (
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/hotp"

	"github.com/MustardSeedNetworks/roots/pkg/credstore"
	"github.com/MustardSeedNetworks/roots/pkg/totp"
)

// sid is the browser session that begins an enrolment.
const sid = "session-a"

const testHash = "$argon2id$v=19$m=65536,t=3,p=4$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"

type clock struct{ unix atomic.Int64 }

func (c *clock) Now() time.Time          { return time.Unix(c.unix.Load(), 0) }
func (c *clock) step() uint64            { return uint64(max(c.unix.Load(), 0)) / 30 }
func (c *clock) Advance(d time.Duration) { c.unix.Add(int64(d.Seconds())) }

type fixture struct {
	store *credstore.Store
	auth  *totp.Authenticator
	clock *clock
}

func newFixture(t *testing.T, claimed bool) *fixture {
	t.Helper()
	trust, err := credstore.ProcessTrust()
	if err != nil {
		t.Fatal(err)
	}
	store, err := credstore.Open(filepath.Join(t.TempDir(), "auth"), credstore.Options{Trust: trust})
	if err != nil {
		t.Fatal(err)
	}
	if claimed {
		err = store.Update(func(a *credstore.Account) error {
			a.Username, a.PasswordHash = "admin", testHash
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	c := &clock{}
	c.unix.Store(1_800_000_000)
	return &fixture{store: store, auth: totp.New(store, "Stem", c.Now), clock: c}
}

// code is what an authenticator app shows for secret now.
func (f *fixture) code(t *testing.T, secret string) string {
	t.Helper()
	code, err := hotp.GenerateCodeCustom(secret, f.clock.step(), hotp.ValidateOpts{
		Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// enrol completes an enrolment and returns the secret. The code that
// confirms is spent, so the clock moves on a step before returning.
func (f *fixture) enrol(t *testing.T) string {
	t.Helper()
	e, err := f.auth.BeginEnrolment(sid)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.auth.ConfirmEnrolment(sid, f.epoch(t), f.code(t, e.Secret)); err != nil {
		t.Fatalf("ConfirmEnrolment: %v", err)
	}
	f.clock.Advance(30 * time.Second)
	return e.Secret
}

func TestEnrolment_PersistsOnlyAfterAValidCode(t *testing.T) {
	t.Parallel()
	f := newFixture(t, true)
	if on, err := f.auth.Enabled(); err != nil || on {
		t.Fatalf("Enabled before enrolment = %v, %v", on, err)
	}
	e, err := f.auth.BeginEnrolment(sid)
	if err != nil {
		t.Fatal(err)
	}
	if e.Secret == "" || e.URI == "" {
		t.Fatalf("enrolment = %+v", e)
	}

	if err = f.auth.ConfirmEnrolment(sid, f.epoch(t), "000000"); !errors.Is(err, totp.ErrInvalidCode) {
		t.Fatalf("wrong code: got %v", err)
	}
	if acct, _ := f.store.Account(); acct.TOTPSecret != "" {
		t.Fatal("secret stored before a valid code")
	}

	if err = f.auth.ConfirmEnrolment(sid, f.epoch(t), f.code(t, e.Secret)); err != nil {
		t.Fatalf("right code: %v", err)
	}
	if acct, _ := f.store.Account(); acct.TOTPSecret != e.Secret {
		t.Fatal("secret not stored")
	}
	if on, _ := f.auth.Enabled(); !on {
		t.Fatal("Enabled false after enrolment")
	}
	if err = f.auth.ConfirmEnrolment(sid, f.epoch(t), f.code(t, e.Secret)); !errors.Is(err, totp.ErrNoEnrolment) {
		t.Fatalf("confirming twice: got %v", err)
	}
}

func TestEnrolment_Refusals(t *testing.T) {
	t.Parallel()
	t.Run("already enrolled", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, true)
		f.enrol(t)
		if _, err := f.auth.BeginEnrolment(sid); !errors.Is(err, totp.ErrAlreadyEnrolled) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("unclaimed account", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, false)
		if _, err := f.auth.BeginEnrolment(sid); !errors.Is(err, credstore.ErrUnclaimed) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("nothing staged", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, true)
		if err := f.auth.ConfirmEnrolment(sid, f.epoch(t), "123456"); !errors.Is(err, totp.ErrNoEnrolment) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("staged secret expires", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, true)
		e, err := f.auth.BeginEnrolment(sid)
		if err != nil {
			t.Fatal(err)
		}
		f.clock.Advance(11 * time.Minute)
		if err = f.auth.ConfirmEnrolment(sid, f.epoch(t), f.code(t, e.Secret)); !errors.Is(err, totp.ErrNoEnrolment) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("no session", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, true)
		if _, err := f.auth.BeginEnrolment(""); !errors.Is(err, totp.ErrNoEnrolment) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("another session cannot confirm, nor spend the enrolment", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, true)
		e, err := f.auth.BeginEnrolment(sid)
		if err != nil {
			t.Fatal(err)
		}
		code := f.code(t, e.Secret)
		if err = f.auth.ConfirmEnrolment("session-b", f.epoch(t), code); !errors.Is(err, totp.ErrNoEnrolment) {
			t.Fatalf("other session: got %v", err)
		}
		if err = f.auth.ConfirmEnrolment(sid, f.epoch(t), code); err != nil {
			t.Fatalf("the beginning session after a foreign attempt: %v", err)
		}
	})
	t.Run("beginning again replaces the staged secret", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, true)
		first, _ := f.auth.BeginEnrolment(sid)
		second, err := f.auth.BeginEnrolment(sid)
		if err != nil {
			t.Fatal(err)
		}
		if first.Secret == second.Secret {
			t.Fatal("same secret staged twice")
		}
		if err = f.auth.ConfirmEnrolment(sid, f.epoch(t), f.code(t, first.Secret)); !errors.Is(err, totp.ErrInvalidCode) {
			t.Fatalf("code for the replaced secret: got %v", err)
		}
	})
}

func TestVerify(t *testing.T) {
	t.Parallel()
	t.Run("a code works once", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, true)
		secret := f.enrol(t)
		code := f.code(t, secret)
		if err := f.auth.Verify(code); err != nil {
			t.Fatalf("fresh code: %v", err)
		}
		if err := f.auth.Verify(code); !errors.Is(err, totp.ErrInvalidCode) {
			t.Fatalf("replayed code: got %v", err)
		}
	})
	t.Run("an earlier step cannot be replayed after a later one", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, true)
		secret := f.enrol(t)
		old := f.code(t, secret)
		f.clock.Advance(30 * time.Second)
		if err := f.auth.Verify(f.code(t, secret)); err != nil {
			t.Fatal(err)
		}
		if err := f.auth.Verify(old); !errors.Is(err, totp.ErrInvalidCode) {
			t.Fatalf("earlier step: got %v", err)
		}
	})
	t.Run("the confirming code is spent", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, true)
		e, _ := f.auth.BeginEnrolment(sid)
		code := f.code(t, e.Secret)
		if err := f.auth.ConfirmEnrolment(sid, f.epoch(t), code); err != nil {
			t.Fatal(err)
		}
		if err := f.auth.Verify(code); !errors.Is(err, totp.ErrInvalidCode) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("wrong code", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, true)
		secret := f.enrol(t)
		wrong := f.code(t, secret)
		wrong = string(rune('0'+(wrong[0]-'0'+1)%10)) + wrong[1:]
		if err := f.auth.Verify(wrong); !errors.Is(err, totp.ErrInvalidCode) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("not enrolled", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, true)
		if err := f.auth.Verify("123456"); !errors.Is(err, totp.ErrNotEnrolled) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("survives a restart", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, true)
		secret := f.enrol(t)
		restarted := totp.New(f.store, "Stem", f.clock.Now)
		if err := restarted.Verify(f.code(t, secret)); err != nil {
			t.Fatalf("code after a restart: %v", err)
		}
	})
}

func TestVerify_ConcurrentReplayHasOneWinner(t *testing.T) {
	t.Parallel()
	f := newFixture(t, true)
	code := f.code(t, f.enrol(t))

	const callers = 16
	var won atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range callers {
		wg.Go(func() {
			<-start
			if f.auth.Verify(code) == nil {
				won.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	if got := won.Load(); got != 1 {
		t.Fatalf("%d concurrent uses of one code succeeded, want 1", got)
	}
}

func (f *fixture) epoch(t *testing.T) uint64 {
	t.Helper()
	acct, err := f.store.Account()
	if err != nil {
		t.Fatal(err)
	}
	return acct.Epoch
}

// TestChangesNeedTheirSession: a confirmation or a removal asked for from a
// session that a new password has ended changes nothing.
func TestChangesNeedTheirSession(t *testing.T) {
	t.Parallel()
	newPassword := func(t *testing.T, f *fixture) (ended uint64) {
		t.Helper()
		ended = f.epoch(t)
		if err := f.store.Update(func(a *credstore.Account) error { a.PasswordHash += "x"; return nil }); err != nil {
			t.Fatal(err)
		}
		return ended
	}
	t.Run("confirm", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, true)
		e, err := f.auth.BeginEnrolment(sid)
		if err != nil {
			t.Fatal(err)
		}
		ended := newPassword(t, f)
		if err = f.auth.ConfirmEnrolment(sid, ended, f.code(t, e.Secret)); !errors.Is(err, credstore.ErrSessionEnded) {
			t.Errorf("got %v, want ErrSessionEnded", err)
		}
		if on, _ := f.auth.Enabled(); on {
			t.Error("the refused confirmation turned TOTP on")
		}
	})
	t.Run("disable", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, true)
		f.enrol(t)
		if err := f.auth.Disable(newPassword(t, f)); !errors.Is(err, credstore.ErrSessionEnded) {
			t.Errorf("got %v, want ErrSessionEnded", err)
		}
		if on, _ := f.auth.Enabled(); !on {
			t.Error("the refused removal turned TOTP off")
		}
	})
}

func TestDisable(t *testing.T) {
	t.Parallel()
	f := newFixture(t, true)
	secret := f.enrol(t)
	// Spend this step, then disable and re-enrol inside it: the new secret
	// starts from a clean slate, so its first code is not refused as a replay.
	if err := f.auth.Verify(f.code(t, secret)); err != nil {
		t.Fatal(err)
	}
	if err := f.auth.Disable(f.epoch(t)); err != nil {
		t.Fatal(err)
	}
	if on, _ := f.auth.Enabled(); on {
		t.Fatal("still enabled")
	}
	if err := f.auth.Verify(f.code(t, secret)); !errors.Is(err, totp.ErrNotEnrolled) {
		t.Fatalf("got %v", err)
	}
	f.enrol(t)
}

func TestRecoveryClearsTOTP(t *testing.T) {
	t.Parallel()
	f := newFixture(t, true)
	f.enrol(t)
	if err := f.store.ClearSecondFactors(); err != nil {
		t.Fatal(err)
	}
	if on, _ := f.auth.Enabled(); on {
		t.Fatal("TOTP still enabled after recovery cleared the second factors")
	}
}

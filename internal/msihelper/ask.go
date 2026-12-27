// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// These belong to other packages of this module, which would make the program that
// goes into every package several times as large. A test holds them to the originals.
const (
	exitUnfinished    = 3                        // update.ExitUnfinished
	exitCannotTell    = 4                        // update.ExitCannotTell
	certificateRecord = "trust/trusted-root.crt" // truststore.Record
	updateRequest     = "update-request.json"    // update.RequestName
	maxRecord         = 256 << 10
)

// answerTimeout is for the product's program, so that one that hangs does not hold
// the uninstall.
var answerTimeout = 2 * time.Minute

// outputDelay is for the rest of its output after it has ended.
var outputDelay = 10 * time.Second

var errUnfinished = errors.New("nothing was removed, because an update is unfinished. " +
	"To remove the product and all its data instead, uninstall with PURGE=1")

var errNoAnswer = errors.New("it did not finish in time and was ended")

// ask runs the program and returns its exit code. What it prints goes to out.
func ask(out io.Writer, program string, args ...string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), answerTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	// Not the installer's own output, which a program that this one starts would keep
	// open: the installer reads until it is closed, however long that takes.
	through := struct{ io.Writer }{out}
	cmd.Stdout, cmd.Stderr, cmd.WaitDelay = through, through, outputDelay
	ended := false // by the time limit, which is no error if the program was faster
	cmd.Cancel = func() error {
		err := cmd.Process.Kill()
		ended = err == nil
		return err
	}
	err := cmd.Run()
	if ended {
		return 0, errNoAnswer
	}
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		return 0, nil // it ended well, and only its output was still open
	}
	return 0, err
}

// checkUpdate fails the uninstall if an update is unfinished: only the installed
// program can finish it, and without that the data may be no use to a later
// install. The tasks are off before it is asked, so that none starts an update
// after the answer. A program that cannot answer could not finish an update either,
// so the uninstall goes on.
func checkUpdate(s setup) error {
	if err := pauseTasks(s); err != nil {
		s.say("%v", err)
	}
	program, err := s.program()
	if err != nil {
		s.say("Whether an update is unfinished was not asked: %v", err)
		return nil
	}
	code, err := ask(s.out, program, "update", "--unfinished")
	if err != nil {
		s.say("The product did not say whether an update is unfinished, and the uninstall goes on: %v", err)
		return nil
	}
	if code == exitUnfinished || code == exitCannotTell {
		return errors.Join(errUnfinished, resumeTasks(s))
	}
	return nil
}

// untrust has the product remove its certificates from the trusted ones, and looks
// itself whether they are gone. What the product had on record is not all that it
// removes, so without its word that it is done something can be left.
func untrust(s setup) error {
	fingerprints, err := s.certificates()
	program, programErr := s.program()
	if programErr == nil {
		var code int
		if code, programErr = ask(s.out, program, "install-ca", "--uninstall"); programErr == nil && code != 0 {
			programErr = fmt.Errorf("the product ended with %d when it was asked to remove it", code)
		}
	}
	unsure := errors.Join(err, programErr)
	var left []string
	for _, fingerprint := range fingerprints {
		thumbprint, err := s.trusted(fingerprint)
		if thumbprint != "" {
			left = append(left, fmt.Sprintf("Windows still trusts a certificate of %s. Remove it with: certutil -delstore Root %s",
				s.Name, thumbprint))
		} else if err != nil {
			unsure = errors.Join(unsure, fmt.Errorf("look for %s: %w", fingerprint, err))
		}
	}
	if unsure != nil {
		left = append(left, fmt.Sprintf("Windows may still trust a certificate of %s, which could not be checked (%v). "+
			"Look in certlm.msc under Trusted Root Certification Authorities, and delete it there", s.Name, unsure))
	}
	return s.leave("Untrust", strings.Join(left, "\n"))
}

// untrustUndone is for an uninstall that failed after [untrust].
func untrustUndone(s setup) error {
	f, err := s.found()
	if err == nil && len(f.Certificates) > 0 {
		s.say(`%s is still installed, but Windows may no longer trust its certificate. Run "%s" install-ca again`, s.Name, f.Program)
	}
	return err
}

// certificates are the fingerprints of those that the product had trusted. It takes
// each off its record with the certificate, so they are noted first.
func (s setup) certificates() ([]string, error) {
	now, recordErr := recorded(filepath.Join(s.data, filepath.FromSlash(certificateRecord)))
	var all []string
	err := s.change(func(f *findings) {
		for _, fingerprint := range now {
			if !slices.Contains(f.Certificates, fingerprint) {
				f.Certificates = append(f.Certificates, fingerprint)
			}
		}
		all = f.Certificates
	})
	return all, errors.Join(recordErr, err)
}

func recorded(path string) ([]string, error) {
	file, err := securedir.OpenFile(path, os.O_RDONLY, securedir.Options{})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxRecord+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxRecord {
		return nil, fmt.Errorf("%s is too large for a list of certificates", path)
	}
	var fingerprints []string
	for rest := bytes.TrimSpace(data); len(rest) > 0; rest = bytes.TrimSpace(rest) {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil || block.Type != "CERTIFICATE" {
			return fingerprints, fmt.Errorf("%s holds something that is no certificate", path)
		}
		fingerprints = append(fingerprints, fingerprintOf(block.Bytes))
	}
	return fingerprints, nil
}

// fingerprintOf is the SHA-256 of a DER certificate in the form that browsers show.
func fingerprintOf(der []byte) string {
	return strings.ReplaceAll(fmt.Sprintf("% X", sha256.Sum256(der)), " ", ":")
}

// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// verifyLine is what `dpkg --verify` and `rpm -V` say of a file that differs: one character
// for each thing compared, then what kind of file it is, if it is a special one.
var verifyLine = regexp.MustCompile(`^(?:([SM5DLUGTP.?]{9})|(missing)) +(?:([a-z]) )? *(/.+)$`)

// changedFiles is an error if out names a file of a package that is not as the package
// brought it. Configuration (c) is the administrator's to change, and the ghosts of rpm (g)
// are not the package's own. allowed are the differences that do not count.
func changedFiles(out, allowed string) error {
	for line := range strings.Lines(out) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		found := verifyLine.FindStringSubmatch(line)
		if found == nil {
			return fmt.Errorf("the package manager says %q", line)
		}
		differs, kind, path := found[1], found[3], found[4]
		switch {
		case kind == "c" || kind == "g":
		case found[2] != "" && strings.HasPrefix(path, "/usr/share/doc/"): // an administrator can leave these out
		case found[2] != "":
			return fmt.Errorf("%s is missing", path)
		case strings.Trim(differs, "."+allowed) != "":
			return fmt.Errorf("%s is not as the package brought it (%s)", path, differs)
		}
	}
	return nil
}

// verify runs a command that lists what differs. Its exit status says little: dpkg's is 0
// with a changed file, and rpm's 1 with a difference that belongs there.
func (s systemd) verify(ctx context.Context, allowed string, args ...string) error {
	out, err := s.run(ctx, "env", append([]string{"LC_ALL=C"}, args...)...)
	if err != nil && strings.TrimSpace(string(out)) == "" {
		return err
	}
	return changedFiles(string(out), allowed)
}

// Whole asks dpkg. A package whose script was cut off is half-configured, and one whose
// files were being unpacked is half-installed.
func (m debMethod) Whole(ctx context.Context, version string) error {
	out, err := m.run(ctx, "env", "LC_ALL=C", "dpkg-query", "-W", "-f", "${Status} ${Version}", m.unit)
	if err != nil {
		return err
	}
	have := strings.TrimSpace(string(out))
	// An administrator can put the package on hold, which only says what may happen to it.
	if strings.Replace(have, "hold ", "install ", 1) != "install ok installed "+version {
		return fmt.Errorf("dpkg has it on record as %q", have)
	}
	return m.verify(ctx, "", "dpkg", "--verify", m.unit)
}

// Whole asks rpm. An upgrade that was cut off has both releases on record until the script of
// the new one and the removal of the old one are done. What may differ on a healthy
// installation is what the package's scripts and the service set: the capabilities of the
// program (P), and the rights and the owner (M, U, G) and with them the time (T) of the
// data and log folders. A program that cannot be run for that does not say its version.
func (m rpmMethod) Whole(ctx context.Context, version string) error {
	out, err := m.run(ctx, "env", "LC_ALL=C", "rpm", "-q", "--qf", "%{VERSION} ", m.unit)
	if err != nil {
		return err
	}
	if have := strings.TrimSpace(string(out)); have != version {
		return fmt.Errorf("rpm has %q on record", have)
	}
	return m.verify(ctx, "MUGTP", "rpm", "-V", m.unit)
}

// Whole compares every file of the package with the receipt, which has its size and its
// checksum.
func (m darwinMethod) Whole(ctx context.Context, version string) error {
	receipt, err := m.receipt(ctx)
	if err != nil {
		return err
	}
	if receipt["version"] != version {
		return fmt.Errorf("the receipt is of %q", receipt["version"])
	}
	if receipt["volume"] != "/" || strings.Trim(receipt["location"], "/") != "" {
		return fmt.Errorf("the receipt is for %q on %q", receipt["location"], receipt["volume"])
	}
	id := receipt["package-id"]
	listed, err := m.run(ctx, "lsbom", "-f", "/var/db/receipts/"+id+".bom")
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(listed)) == 0 {
		return fmt.Errorf("the receipt of %s names no files", id)
	}
	for line := range strings.Lines(string(listed)) {
		if err = m.asListed(ctx, strings.TrimSuffix(line, "\n")); err != nil {
			return err
		}
	}
	return nil
}

// receipt is the receipt of the package that brought the program.
func (m darwinMethod) receipt(ctx context.Context) (map[string]string, error) {
	out, err := m.run(ctx, "pkgutil", "--file-info", m.exe)
	if err != nil {
		return nil, err
	}
	id := fields(string(out))["pkgid"]
	if id == "" {
		return nil, errors.New("no receipt has the installed program")
	}
	if strings.Count(string(out), "pkgid: ") > 1 {
		return nil, errors.New("more than one receipt has the installed program")
	}
	out, err = m.run(ctx, "pkgutil", "--pkg-info", id)
	return fields(string(out)), err
}

// fields reads lines such as "version: 1.2.3".
func fields(out string) map[string]string {
	all := map[string]string{}
	for line := range strings.Lines(out) {
		name, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), ": ")
		all[name] = value
	}
	return all
}

// asListed compares a file with its line of the list: path, mode, owner, size and checksum.
func (m darwinMethod) asListed(ctx context.Context, line string) error {
	columns := strings.Split(line, "\t")
	path, ok := strings.CutPrefix(columns[0], "./")
	if len(columns) < 5 || !ok {
		return fmt.Errorf("the receipt says %q", line)
	}
	path = m.root + "/" + path
	size, err := strconv.ParseInt(columns[3], 10, 64)
	if err != nil {
		return fmt.Errorf("the receipt says %q", line)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Size() != size {
		return fmt.Errorf("%s has %d bytes, not %d", path, info.Size(), size)
	}
	out, err := m.run(ctx, "cksum", path)
	if err != nil {
		return err
	}
	if sum, _, _ := strings.Cut(string(out), " "); sum != columns[4] {
		return fmt.Errorf("%s is not as the package brought it", path)
	}
	return nil
}

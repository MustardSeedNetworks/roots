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
// are not the package's own. allowed has, by path, the differences that do not count.
func changedFiles(out string, allowed map[string]string) error {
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
		case strings.Trim(differs, "."+allowed[path]) != "":
			return fmt.Errorf("%s is not as the package brought it (%s)", path, differs)
		}
	}
	return nil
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
	// Its exit status is 0 with a changed file too.
	if out, err = m.run(ctx, "env", "LC_ALL=C", "dpkg", "--verify", m.unit); err != nil {
		return err
	}
	return changedFiles(string(out), nil)
}

// Whole asks rpm. An upgrade that was cut off has both releases on record until the script of
// the new one and the removal of the old one are done. Two things differ on a healthy
// installation, because the package's script and systemd set them: the capabilities of the
// program (P), and the mode (M) of the service's data and log folders.
func (m rpmMethod) Whole(ctx context.Context, version string) error {
	out, err := m.run(ctx, "env", "LC_ALL=C", "rpm", "-q", "--qf", "%{VERSION} ", m.unit)
	if err != nil {
		return err
	}
	if have := strings.TrimSpace(string(out)); have != version {
		return fmt.Errorf("rpm has %q on record", have)
	}
	out, err = m.run(ctx, "env", "LC_ALL=C", "rpm", "-V", m.unit)
	// 1 is a difference. Anything else is an rpm that did not get to the end of its list.
	if err != nil {
		if ended, ok := errors.AsType[exitCoder](err); !ok || ended.ExitCode() != 1 || len(bytes.TrimSpace(out)) == 0 {
			return err
		}
	}
	return changedFiles(string(out), map[string]string{
		m.exe: "P", "/var/lib/" + m.unit: "M", "/var/log/" + m.unit: "M",
	})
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

// Whole goes by the record of Windows Installer, which it writes at the end of a package. It
// undoes one that was cut off, and there is no entry until then. The files are not compared:
// it has no question for that which changes nothing.
func (m msiMethod) Whole(_ context.Context, version string) error {
	if working, err := m.installer.Working(); err != nil {
		return err
	} else if working {
		return says(fmt.Errorf("%w: Windows Installer is working", errPackagesBusy), textPackagesBusy, nil)
	}
	code, others, err := m.otherEntries(version)
	if err != nil {
		return err
	}
	if len(others) > 0 {
		return fmt.Errorf("%d other versions are on record beside %s", len(others), version)
	}
	local, err := m.installer.Local(code)
	if err == nil && !local {
		err = fmt.Errorf("%s is on record and not on this computer", version)
	}
	return err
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

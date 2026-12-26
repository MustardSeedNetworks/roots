// SPDX-License-Identifier: BUSL-1.1

// Package clihelp adapts the examples in a product's command help to the system
// it runs on. A product writes them once, for a Unix shell.
package clihelp

import (
	"regexp"
	"strings"
)

// administratorNote stands once above examples that need an administrator.
const administratorNote = "  Run these in a terminal opened as administrator."

var (
	sudo = regexp.MustCompile(`^sudo (-u \S+ )?`)
	// unixShell is a root folder, a null device, a pipe or shell syntax: Windows has no head or grep.
	unixShell = regexp.MustCompile(`[ >=]/|\$\(|\|\|| \| `)
)

// WindowsExample is example as it is typed on Windows. An example is one or more
// blocks with an empty line between them, each a comment and its commands. A
// block that Windows cannot run is left out: one that calls a program other than
// product, or needs a Unix folder or shell. The result is empty when none is left.
func WindowsExample(product, example string) string {
	var blocks []string
	administrator := false
	for block := range strings.SplitSeq(example, "\n\n") {
		text, elevated, ok := windowsBlock(product, block)
		if !ok {
			continue
		}
		blocks = append(blocks, text)
		administrator = administrator || elevated
	}
	if administrator {
		blocks = append([]string{administratorNote}, blocks...)
	}
	return strings.Join(blocks, "\n\n")
}

// windowsBlock is one block, whether it needs an administrator, and whether
// Windows can run it.
func windowsBlock(product, block string) (string, bool, bool) {
	var lines []string
	elevated := false
	for line := range strings.SplitSeq(block, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			lines = append(lines, "  "+line)
			continue
		}
		for step := range strings.SplitSeq(line, " && ") {
			bare := sudo.ReplaceAllString(step, "")
			elevated = elevated || bare != step
			command, ok := windowsCommand(product, bare)
			if !ok {
				return "", false, false
			}
			lines = append(lines, "  "+command)
		}
	}
	return strings.Join(lines, "\n"), elevated, true
}

func windowsCommand(product, command string) (string, bool) {
	for _, verb := range []string{"start", "stop"} {
		if command == "systemctl "+verb+" "+product {
			return product + " service " + verb, true
		}
	}
	if !strings.HasPrefix(command, product+" ") || unixShell.MatchString(command) {
		return "", false
	}
	// PowerShell takes no <, and Windows PowerShell turns "ñ" in a pipe into "?".
	if strings.Contains(command, " < ") {
		return `cmd /c "` + command + `"`, true
	}
	return command, true
}

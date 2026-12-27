// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package iperf3

import "os/exec"

const program = "iperf3"

func wingetDirs() []string { return nil }

// account is empty: the program runs as whoever starts it.
func account() string { return "" }

func confine(*exec.Cmd) error { return nil }

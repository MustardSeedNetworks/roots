// SPDX-License-Identifier: BUSL-1.1

// Command times prints how long each test of pkg/update takes, longest first.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sort"
)

func main() {
	race := "-race=false"
	if len(os.Args) == 1 {
		race = "-race"
	}
	cmd := exec.CommandContext(context.Background(), "go", "test", race, "-json", "-timeout", "25m", "./pkg/update")
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		panic(err)
	}
	type event struct {
		Action, Test string
		Elapsed      float64
	}
	var ended []event
	lines := bufio.NewScanner(out)
	lines.Buffer(nil, 16<<20)
	for lines.Scan() {
		var e event
		if json.Unmarshal(lines.Bytes(), &e) == nil && (e.Action == "pass" || e.Action == "fail" || e.Action == "skip") {
			ended = append(ended, e)
		}
	}
	sort.SliceStable(ended, func(i, j int) bool { return ended[i].Elapsed > ended[j].Elapsed })
	for _, e := range ended {
		fmt.Printf("TIME %8.2f %s %s\n", e.Elapsed, e.Action, e.Test)
	}
	if err = cmd.Wait(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}

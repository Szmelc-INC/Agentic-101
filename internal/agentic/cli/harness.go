package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
)

func init() { Register(80, harnessCmd) }

type harnessInfo struct {
	Name     string   `json:"name"`
	Detected bool     `json:"detected"`
	Paths    []string `json:"paths"`
	Present  []string `json:"present"`
	Files    int      `json:"files"`
	Exclude  []string `json:"exclude"`
}

func harnessCmd(e *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "harness",
		Short: "Agent harnesses (Claude Code, ...): which exist here and what config they own",
		Long: "A harness is an agent CLI plus the config files it reads under $HOME.\n" +
			"config, snapshot and profile only ever read or write those paths.",
	}
	list := &cobra.Command{
		Use:     "list",
		Short:   "List known harnesses, their config paths and exclusions",
		Example: "  agentic harness list\n  agentic harness list --json | jq '.[0].paths'",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			infos, err := harnessInfos()
			if err != nil {
				return err
			}
			if e.JSON {
				return e.PrintJSON(infos)
			}
			rows := make([][]string, 0, len(infos))
			for _, i := range infos {
				rows = append(rows, []string{i.Name, yesNo(e, i.Detected), fmt.Sprintf("%d/%d", len(i.Present), len(i.Paths)), fmt.Sprint(i.Files)})
			}
			printTable(e, []string{"NAME", "DETECTED", "PATHS", "FILES"}, rows, map[int]bool{2: true, 3: true})
			if e.Verbose {
				for _, i := range infos {
					fmt.Fprintf(e.Out, "\n%s\n", e.St.Header.Render(i.Name))
					for _, p := range i.Paths {
						fmt.Fprintf(e.Out, "  ~/%s\n", p)
					}
					fmt.Fprintf(e.Out, "  %s %s\n", e.St.Dim.Render("never captured:"), strings.Join(i.Exclude, " "))
				}
			}
			return nil
		},
	}
	detect := &cobra.Command{
		Use:     "detect",
		Short:   "Print the harnesses installed on this machine",
		Example: "  agentic harness detect\n  agentic harness detect --json",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			home, err := harness.Home()
			if err != nil {
				return err
			}
			found := []string{}
			for _, n := range harness.Names() {
				if h, _ := harness.Get(n); h.Detect != nil && h.Detect(home) {
					found = append(found, n)
				}
			}
			if e.JSON {
				return e.PrintJSON(map[string][]string{"detected": found})
			}
			if len(found) == 0 {
				fmt.Fprintln(e.Out, e.St.Dim.Render("no known harness found"))
			}
			for _, n := range found {
				fmt.Fprintln(e.Out, n)
			}
			return nil
		},
	}
	cmd.AddCommand(list, detect, harnessInfoCmd(e), harnessInstallCmd(e))
	return cmd
}

func harnessInfos() ([]harnessInfo, error) {
	home, err := harness.Home()
	if err != nil {
		return nil, err
	}
	var out []harnessInfo
	for _, n := range harness.Names() {
		h, _ := harness.Get(n)
		i, err := infoFor(h, home)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, nil
}

func infoFor(h harness.Harness, home string) (harnessInfo, error) {
	i := harnessInfo{Name: h.Name, Detected: h.Detect != nil && h.Detect(home), Paths: h.Paths, Present: []string{},
		Exclude: append(harness.HardExclusions(), h.Exclude...)}
	for _, p := range h.Paths {
		if _, err := os.Lstat(filepath.Join(home, filepath.FromSlash(strings.TrimSuffix(p, "/")))); err == nil {
			i.Present = append(i.Present, p)
		}
	}
	files, err := h.Files(home)
	if err != nil {
		return i, err
	}
	i.Files = len(files)
	return i, nil
}

// splitHarness takes an optional leading harness name off args (default
// harness.Default), so `snapshot list` and `snapshot list claude-code` agree.
func splitHarness(args []string) (harness.Harness, []string, error) {
	if len(args) > 0 {
		if h, err := harness.Get(args[0]); err == nil {
			return h, args[1:], nil
		}
	}
	h, err := harness.Get(harness.Default)
	return h, args, err
}

// compHarnessThen completes an optional leading harness, then next(h, rest).
func compHarnessThen(next func(h harness.Harness, rest []string) []string) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		var out []string
		if len(args) == 0 {
			out = append(out, harness.Names()...)
		}
		if h, rest, err := splitHarness(args); err == nil && next != nil {
			out = append(out, next(h, rest)...)
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}

func printTable(e *Env, head []string, rows [][]string, right map[int]bool) {
	tbl := e.St.Table(head, rows, right)
	for _, line := range strings.Split(strings.TrimRight(tbl, "\n"), "\n") {
		fmt.Fprintln(e.Out, "  "+line)
	}
}

func yesNo(e *Env, b bool) string {
	if b {
		return e.St.Accent.Bold(true).Render("yes")
	}
	return e.St.Dim.Render("no")
}

func humanBytes(n int64) string {
	switch {
	case n >= 10<<20:
		return fmt.Sprintf("%dM", n>>20)
	case n >= 10<<10:
		return fmt.Sprintf("%dK", n>>10)
	}
	return fmt.Sprintf("%dB", n)
}

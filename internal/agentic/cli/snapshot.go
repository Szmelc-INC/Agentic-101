package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
	"github.com/Szmelc-INC/Agentic-101/internal/snapshot"
)

func init() { Register(30, snapshotCmd) }

type snapSummary struct {
	ID     string `json:"id"`
	Time   string `json:"time"`
	Label  string `json:"label,omitempty"`
	Source string `json:"source,omitempty"`
	Files  int    `json:"files"`
	Size   int64  `json:"size"`
	Dir    string `json:"dir"`
}

func summarize(s snapshot.Snapshot) snapSummary {
	return snapSummary{ID: s.ID, Time: s.Time.Local().Format("2006-01-02 15:04:05"), Label: s.Label, Source: s.Source,
		Files: len(s.Entries), Size: s.Size(), Dir: s.Dir}
}

func snapshotIDs(h harness.Harness) []string {
	ss, _ := snapshot.List(h)
	out := make([]string, 0, len(ss))
	for _, s := range ss {
		out = append(out, s.ID)
	}
	return out
}

func compSnapshotIDs(upTo int, extra ...string) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return compHarnessThen(func(h harness.Harness, rest []string) []string {
		if len(rest) >= upTo {
			return nil
		}
		return append(append([]string{}, extra...), snapshotIDs(h)...)
	})
}

func snapshotCmd(e *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "snapshot",
		Short: "Snapshots of a harness config: create, list, diff, restore (always undoable), prune",
		Long: "A snapshot is a full copy of a harness's config files (see `agentic harness list -v`)\n" +
			"under $XDG_DATA_HOME/agentic/snapshots/<harness>/<id>/. Restore takes a pre-restore\n" +
			"snapshot first and prints the command that undoes it. The harness argument is\n" +
			"optional (default " + harness.Default + ").",
	}
	create := &cobra.Command{
		Use:               "create [harness] [label]",
		Short:             "Snapshot the live config now",
		Example:           "  agentic snapshot create\n  agentic snapshot create claude-code before-plugin-update",
		Args:              cobra.MaximumNArgs(2),
		ValidArgsFunction: compHarnessThen(nil),
		RunE: func(_ *cobra.Command, args []string) error {
			h, rest, err := splitHarness(args)
			if err != nil {
				return err
			}
			if len(rest) > 1 {
				return fmt.Errorf("unexpected %q", rest[1])
			}
			s, err := snapshot.Create(h, strings.Join(rest, ""))
			if err != nil {
				return err
			}
			if e.JSON {
				return e.PrintJSON(summarize(s))
			}
			fmt.Fprintf(e.Out, "%s %s  %s\n", e.St.Accent.Bold(true).Render("created"), s.ID,
				e.St.Dim.Render(fmt.Sprintf("%d files, %s", len(s.Entries), humanBytes(s.Size()))))
			return nil
		},
	}
	list := &cobra.Command{
		Use:               "list [harness]",
		Short:             "List snapshots, newest first",
		Example:           "  agentic snapshot list\n  agentic snapshot list claude-code --json | jq -r '.[0].id'",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: compHarnessThen(nil),
		RunE: func(_ *cobra.Command, args []string) error {
			h, rest, err := splitHarness(args)
			if err != nil {
				return err
			}
			if len(rest) > 0 {
				return fmt.Errorf("unknown harness %q (known: %s)", rest[0], strings.Join(harness.Names(), ", "))
			}
			ss, err := snapshot.List(h)
			if err != nil {
				return err
			}
			out := make([]snapSummary, 0, len(ss))
			for _, s := range ss {
				out = append(out, summarize(s))
			}
			if e.JSON {
				return e.PrintJSON(out)
			}
			if len(out) == 0 {
				fmt.Fprintln(e.Out, e.St.Dim.Render("no "+h.Name+" snapshots yet (agentic snapshot create)"))
				return nil
			}
			rows := make([][]string, 0, len(out))
			for _, s := range out {
				rows = append(rows, []string{s.ID, s.Time, fmt.Sprint(s.Files), humanBytes(s.Size), s.Source})
			}
			printTable(e, []string{"ID", "TIME", "FILES", "SIZE", "SOURCE"}, rows, map[int]bool{2: true, 3: true})
			return nil
		},
	}
	diff := &cobra.Command{
		Use:   "diff [harness] <id> [id2|live]",
		Short: "Compare a snapshot with live (default) or another snapshot",
		Example: "  agentic snapshot diff latest\n  agentic snapshot diff claude-code 20261225-101500 20261225-120000\n" +
			"  agentic snapshot diff latest --json | jq '.changes[] | {path,status}'",
		Args:              cobra.RangeArgs(1, 3),
		ValidArgsFunction: compSnapshotIDs(2, snapshot.Latest, snapshot.Live),
		RunE: func(_ *cobra.Command, args []string) error {
			h, rest, err := splitHarness(args)
			if err != nil {
				return err
			}
			if len(rest) == 0 || len(rest) > 2 {
				return fmt.Errorf("want <id> [id2|live]")
			}
			b := snapshot.Live
			if len(rest) == 2 {
				b = rest[1]
			}
			d, err := snapshot.Diff(h, rest[0], b)
			if err != nil {
				return err
			}
			return printDiff(e, d)
		},
	}
	var ro snapshot.Options
	restore := &cobra.Command{
		Use:   "restore [harness] <id>",
		Short: "Write a snapshot back to the live config (takes a pre-restore snapshot first)",
		Long: "Writes every file of the snapshot whose content, mode or link differs from live,\n" +
			"atomically. Live files the snapshot lacks are kept unless --exact (then they are\n" +
			"removed; only inside the harness paths, never excluded files, never directories).\n" +
			"Before writing, a pre-restore snapshot is taken; the undo command is printed.",
		Example: "  agentic snapshot restore 20261225-101500 --dry-run\n" +
			"  agentic snapshot restore claude-code 20261225-101500\n" +
			"  agentic snapshot restore claude-code 20261225-103000-pre-restore --exact   # undo",
		Args:              cobra.RangeArgs(1, 2),
		ValidArgsFunction: compSnapshotIDs(1, snapshot.Latest),
		RunE: func(_ *cobra.Command, args []string) error {
			h, rest, err := splitHarness(args)
			if err != nil {
				return err
			}
			if len(rest) != 1 {
				return fmt.Errorf("want exactly one snapshot id (agentic snapshot list %s)", h.Name)
			}
			r, err := snapshot.Restore(h, rest[0], ro)
			if err != nil {
				return err
			}
			return printResult(e, r)
		},
	}
	restore.Flags().BoolVar(&ro.Exact, "exact", false, "also remove live config files the snapshot lacks")
	restore.Flags().BoolVarP(&ro.DryRun, "dry-run", "n", false, "print the plan, change nothing")
	var keep int
	var pruneDry bool
	prune := &cobra.Command{
		Use:               "prune [harness]",
		Short:             "Delete all but the newest N snapshots",
		Example:           "  agentic snapshot prune --keep 10 --dry-run\n  agentic snapshot prune claude-code --keep 20",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: compHarnessThen(nil),
		RunE: func(_ *cobra.Command, args []string) error {
			h, rest, err := splitHarness(args)
			if err != nil {
				return err
			}
			if len(rest) > 0 {
				return fmt.Errorf("unknown harness %q (known: %s)", rest[0], strings.Join(harness.Names(), ", "))
			}
			var gone []string
			if pruneDry {
				if keep < 1 {
					return fmt.Errorf("keep must be >= 1")
				}
				ids := snapshotIDs(h)
				if len(ids) > keep {
					gone = ids[keep:]
				}
			} else if gone, err = snapshot.Prune(h, keep); err != nil {
				return err
			}
			if gone == nil {
				gone = []string{}
			}
			if e.JSON {
				return e.PrintJSON(map[string]any{"harness": h.Name, "dry_run": pruneDry, "removed": gone})
			}
			verb := "removed"
			if pruneDry {
				verb = "would remove"
			}
			for _, id := range gone {
				fmt.Fprintf(e.Out, "  %s %s\n", e.St.Danger.Render(verb), id)
			}
			fmt.Fprintln(e.Out, e.St.Dim.Render(fmt.Sprintf("%s %d snapshots, kept the newest %d", verb, len(gone), keep)))
			return nil
		},
	}
	prune.Flags().IntVarP(&keep, "keep", "k", 20, "snapshots to keep (>= 1)")
	prune.Flags().BoolVarP(&pruneDry, "dry-run", "n", false, "list what would be removed")
	cmd.AddCommand(create, list, diff, restore, prune)
	return cmd
}

func printResult(e *Env, r snapshot.Result) error {
	if e.JSON {
		return e.PrintJSON(r)
	}
	fmt.Fprint(e.Out, RenderResult(e, r))
	return nil
}

// RenderResult is the text form of an apply Result.
func RenderResult(e *Env, r snapshot.Result) string {
	s := e.St
	var b strings.Builder
	head := r.Harness + " <- " + r.Source
	if r.DryRun {
		head += "  " + s.Highlight.Render(" dry run ")
	}
	fmt.Fprintln(&b, s.Title.Render(head))
	for _, a := range r.Actions {
		op := fmt.Sprintf("%-6s", a.Op)
		switch a.Op {
		case snapshot.OpCreate, snapshot.OpUpdate:
			op = s.Accent.Render(op)
		case snapshot.OpDelete:
			op = s.Danger.Render(op)
		default:
			op = s.Dim.Render(op)
		}
		line := fmt.Sprintf("  %s %s", op, a.Path)
		if a.Reason != "" {
			line += "  " + s.Dim.Render(a.Reason)
		}
		fmt.Fprintln(&b, line)
	}
	n := r.Changes()
	switch {
	case n == 0:
		fmt.Fprintln(&b, s.Dim.Render(fmt.Sprintf("nothing to change (%d unchanged)", r.Unchanged)))
	case r.DryRun:
		fmt.Fprintln(&b, s.Dim.Render(fmt.Sprintf("would change %d files (%d unchanged); nothing written", n, r.Unchanged)))
	default:
		fmt.Fprintln(&b, s.Dim.Render(fmt.Sprintf("changed %d files (%d unchanged)", n, r.Unchanged)))
	}
	if u := r.UndoHint(); u != "" {
		fmt.Fprintf(&b, "%s %s\n", s.Header.Render("undo:"), u)
	}
	return b.String()
}

package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
	"github.com/Szmelc-INC/Agentic-101/internal/profile"
	"github.com/Szmelc-INC/Agentic-101/internal/snapshot"
)

func init() { Register(60, profileCmd) }

type profSummary struct {
	Name   string `json:"name"`
	Active bool   `json:"active"`
	Time   string `json:"time"`
	Source string `json:"source,omitempty"`
	Files  int    `json:"files"`
	Size   int64  `json:"size"`
	Dir    string `json:"dir"`
}

func profileCmd(e *Env) *cobra.Command {
	var hname string
	getH := func() (harness.Harness, error) { return harness.Get(hname) }
	compNames := func(n int, extra ...string) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) >= n {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			h, err := getH()
			if err != nil {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return append(append([]string{}, extra...), profile.Names(h)...), cobra.ShellCompDirectiveNoFileComp
		}
	}
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Named config bundles per harness: new, use (always undoable), diff, delete",
		Long: "A profile is a stored copy of a harness's config files (same format as a snapshot)\n" +
			"under $XDG_DATA_HOME/agentic/profiles/<harness>/<name>/. `profile use` snapshots the\n" +
			"live config first (pre-profile-<name>) and prints the command that undoes it.",
	}
	cmd.PersistentFlags().StringVarP(&hname, "harness", "H", harness.Default, "harness the profile belongs to")
	_ = cmd.RegisterFlagCompletionFunc("harness", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return harness.Names(), cobra.ShellCompDirectiveNoFileComp
	})
	list := &cobra.Command{
		Use:     "list",
		Short:   "List profiles (the active one is marked)",
		Example: "  agentic profile list\n  agentic profile list --json | jq -r '.[] | select(.active) | .name'",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			h, err := getH()
			if err != nil {
				return err
			}
			ps, err := profile.List(h)
			if err != nil {
				return err
			}
			out := make([]profSummary, 0, len(ps))
			for _, p := range ps {
				out = append(out, profSummary{Name: p.ID, Active: p.Active, Time: p.Time.Local().Format("2006-01-02 15:04"),
					Source: p.Source, Files: len(p.Entries), Size: p.Size(), Dir: p.Dir})
			}
			if e.JSON {
				return e.PrintJSON(out)
			}
			if len(out) == 0 {
				fmt.Fprintln(e.Out, e.St.Dim.Render("no "+h.Name+" profiles yet (agentic profile new <name>)"))
				return nil
			}
			rows := make([][]string, 0, len(out))
			for _, p := range out {
				act := ""
				if p.Active {
					act = e.St.Accent.Bold(true).Render("*")
				}
				rows = append(rows, []string{act, p.Name, fmt.Sprint(p.Files), humanBytes(p.Size), p.Time, p.Source})
			}
			printTable(e, []string{" ", "NAME", "FILES", "SIZE", "CREATED", "SOURCE"}, rows, map[int]bool{2: true, 3: true})
			return nil
		},
	}
	show := &cobra.Command{
		Use:               "show <name>",
		Short:             "List the files a profile holds",
		Example:           "  agentic profile show work\n  agentic profile show work --json | jq '.entries | length'",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: compNames(1),
		RunE: func(_ *cobra.Command, args []string) error {
			h, err := getH()
			if err != nil {
				return err
			}
			p, err := profile.Show(h, args[0])
			if err != nil {
				return err
			}
			if e.JSON {
				return e.PrintJSON(p)
			}
			state := ""
			if p.Active {
				state = "  " + e.St.Accent.Bold(true).Render("active")
			}
			fmt.Fprintf(e.Out, "%s%s  %s\n", e.St.Title.Render(h.Name+" profile "+p.ID), state,
				e.St.Dim.Render(fmt.Sprintf("from %s, %s", p.Source, p.Time.Local().Format("2006-01-02 15:04"))))
			rows := make([][]string, 0, len(p.Entries))
			for _, en := range p.Entries {
				hash := en.SHA256
				if len(hash) > 12 {
					hash = hash[:12]
				}
				if en.Link != "" {
					hash = e.St.Dim.Render("-> " + en.Link)
				}
				rows = append(rows, []string{"~/" + en.Path, humanBytes(en.Size), fmt.Sprintf("%04o", uint32(en.Mode)), hash})
			}
			printTable(e, []string{"PATH", "SIZE", "MODE", "SHA256"}, rows, map[int]bool{1: true})
			return nil
		},
	}
	var from string
	newCmd := &cobra.Command{
		Use:   "new <name>",
		Short: "Save a profile from the live config (default), a snapshot or another profile",
		Example: "  agentic profile new work\n  agentic profile new clean --from 20261225-101500\n" +
			"  agentic profile new work2 --from profile:work",
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			h, err := getH()
			if err != nil {
				return err
			}
			p, err := profile.New(h, args[0], from)
			if err != nil {
				return err
			}
			if e.JSON {
				return e.PrintJSON(p)
			}
			fmt.Fprintf(e.Out, "%s %s  %s\n", e.St.Accent.Bold(true).Render("saved"), p.ID,
				e.St.Dim.Render(fmt.Sprintf("%d files from %s", len(p.Entries), p.Source)))
			return nil
		},
	}
	newCmd.Flags().StringVar(&from, "from", snapshot.Live, "live | <snapshot-id> | latest | profile:<name>")
	_ = newCmd.RegisterFlagCompletionFunc("from", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		h, err := getH()
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		out := append([]string{snapshot.Live, snapshot.Latest}, snapshotIDs(h)...)
		for _, n := range profile.Names(h) {
			out = append(out, "profile:"+n)
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	})
	var uo snapshot.Options
	use := &cobra.Command{
		Use:   "use <name>",
		Short: "Switch the live config to a profile (snapshots first; --dry-run shows the plan)",
		Long: "Writes the profile's files whose content, mode or link differ from live, atomically,\n" +
			"after taking a pre-profile-<name> snapshot. Live files the profile lacks are kept\n" +
			"unless --exact (removed only inside the harness paths; never excluded files).",
		Example:           "  agentic profile use work --dry-run\n  agentic profile use work\n  agentic profile use clean --exact",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: compNames(1),
		RunE: func(_ *cobra.Command, args []string) error {
			h, err := getH()
			if err != nil {
				return err
			}
			r, err := profile.Use(h, args[0], uo)
			if err != nil {
				return err
			}
			return printResult(e, r)
		},
	}
	use.Flags().BoolVar(&uo.Exact, "exact", false, "also remove live config files the profile lacks")
	use.Flags().BoolVarP(&uo.DryRun, "dry-run", "n", false, "print the plan, change nothing")
	diff := &cobra.Command{
		Use:   "diff <name> [live|<profile>|snapshot:<id>]",
		Short: "Compare a profile with live (default), another profile or a snapshot",
		Example: "  agentic profile diff work\n  agentic profile diff work clean\n" +
			"  agentic profile diff work snapshot:latest --json",
		Args:              cobra.RangeArgs(1, 2),
		ValidArgsFunction: compNames(2, snapshot.Live),
		RunE: func(_ *cobra.Command, args []string) error {
			h, err := getH()
			if err != nil {
				return err
			}
			against := snapshot.Live
			if len(args) == 2 {
				against = args[1]
			}
			d, err := profile.Diff(h, args[0], against)
			if err != nil {
				return err
			}
			return printDiff(e, d)
		},
	}
	var force bool
	del := &cobra.Command{
		Use:               "delete <name>",
		Short:             "Delete a profile (refuses the active one without --force; keeps a snapshot copy)",
		Example:           "  agentic profile delete old\n  agentic profile delete work --force",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: compNames(1),
		RunE: func(_ *cobra.Command, args []string) error {
			h, err := getH()
			if err != nil {
				return err
			}
			keep, err := profile.Delete(h, args[0], force)
			if err != nil {
				return err
			}
			undo := fmt.Sprintf("agentic profile new %s --from %s", args[0], keep)
			if h.Name != harness.Default {
				undo += " -H " + h.Name
			}
			if e.JSON {
				return e.PrintJSON(map[string]string{"deleted": args[0], "kept_snapshot": keep, "undo": undo})
			}
			fmt.Fprintf(e.Out, "%s %s\n%s %s\n", e.St.Danger.Render("deleted"), args[0], e.St.Header.Render("undo:"), undo)
			return nil
		},
	}
	del.Flags().BoolVarP(&force, "force", "f", false, "delete even the active profile")
	cmd.AddCommand(list, show, newCmd, use, diff, del)
	return cmd
}

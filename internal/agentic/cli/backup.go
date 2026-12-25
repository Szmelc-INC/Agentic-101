package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/backup"
	"github.com/Szmelc-INC/Agentic-101/internal/harness"
)

func init() { Register(50, backupCmd) }

// BackupRunner runs systemctl for `backup schedule` (tests replace it).
var BackupRunner backup.Runner = backup.ExecRunner

// BackupExe is the binary the schedule runs (tests replace it).
var BackupExe = func() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p, nil
}

// resolveScopes turns CLI scope specs into absolute, validated specs:
// "sessions" = the project root (--root), "sessions:<rel>" is made absolute.
func resolveScopes(e *Env, specs []string) ([]backup.Scope, error) {
	if len(specs) == 0 {
		specs = backup.DefaultScopes(absRoot(e))
	}
	out := make([]string, 0, len(specs))
	for _, sp := range specs {
		for _, one := range strings.Split(sp, ",") {
			one = strings.TrimSpace(one)
			if kind, arg, _ := strings.Cut(one, ":"); kind == backup.KindSessions {
				switch {
				case arg == "":
					arg = absRoot(e)
				case !filepath.IsAbs(arg):
					a, err := filepath.Abs(arg)
					if err != nil {
						return nil, err
					}
					arg = a
				}
				one = backup.KindSessions + ":" + arg
			}
			if one != "" {
				out = append(out, one)
			}
		}
	}
	return backup.ParseScopes(out)
}

func absRoot(e *Env) string {
	r := e.ProjectRoot()
	if a, err := filepath.Abs(r); err == nil {
		return a
	}
	return r
}

func backupIDs(extra ...string) []string {
	es, _ := backup.List()
	out := append([]string{}, extra...)
	for _, b := range es {
		out = append(out, b.ID)
	}
	return out
}

func compBackupIDs(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return backupIDs(backup.Latest), cobra.ShellCompDirectiveNoFileComp
}

func compScopes(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	out := []string{backup.KindSessions, backup.KindData}
	for _, n := range harness.Names() {
		out = append(out, backup.KindHarness+":"+n)
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

// BackupAge is a short age ("3m", "5h", "2d").
func BackupAge(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func backupCmd(e *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "backup",
		Short: "Backups of harness configs, session boards and agentic data: run, list, verify, restore, schedule, prune",
		Long: "A backup is one tar.gz (optionally gpg/age-encrypted) under $XDG_DATA_HOME/agentic/backups/,\n" +
			"indexed in index.json with its sha256. Scopes: harness:<name> (the same file set as\n" +
			"snapshots; secrets are never archived), sessions[:<root>] (a project's .sessions/),\n" +
			"data (the agentic data dir minus backups/). Default: harness:" + harness.Default + " plus\n" +
			"sessions of the project root when it has a .sessions/ dir.\n" +
			"Restoring in place always takes an undo point first.",
	}
	var scopes []string
	var label string
	var encrypt bool
	var pruneKeep int
	var pruneOlder string
	run := &cobra.Command{
		Use:   "run",
		Short: "Write a backup now",
		Example: "  agentic backup run\n  agentic backup run --scope harness:claude-code --scope data --label before-upgrade\n" +
			"  AGENTIC_BACKUP_PASSPHRASE=... agentic backup run --encrypt --prune-keep 14",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			ss, err := resolveScopes(e, scopes)
			if err != nil {
				return err
			}
			older, err := backup.ParseAge(pruneOlder)
			if err != nil {
				return err
			}
			b, err := backup.Run(ss, backup.RunOptions{Label: label, Encrypt: encrypt})
			if err != nil {
				return err
			}
			var gone []backup.Entry
			if pruneKeep > 0 || older > 0 {
				if gone, err = backup.Prune(backup.PruneOptions{Keep: pruneKeep, OlderThan: older}); err != nil {
					return fmt.Errorf("backup %s written, prune failed: %w", b.ID, err)
				}
			}
			if e.JSON {
				return e.PrintJSON(map[string]any{"backup": b, "pruned": idsOf(gone)})
			}
			enc := ""
			if b.Encrypted != "" {
				enc = ", " + b.Encrypted
			}
			fmt.Fprintf(e.Out, "%s %s  %s\n", e.St.Accent.Bold(true).Render("backup"), b.ID,
				e.St.Dim.Render(fmt.Sprintf("%d files, %s%s: %s", b.Files, humanBytes(b.Size), enc, strings.Join(b.Scopes, " "))))
			if len(gone) > 0 {
				fmt.Fprintln(e.Out, e.St.Dim.Render(fmt.Sprintf("pruned %d: %s", len(gone), strings.Join(idsOf(gone), " "))))
			}
			return nil
		},
	}
	run.Flags().StringArrayVarP(&scopes, "scope", "s", nil, "scope to back up (repeatable): harness:<name>, sessions[:<root>], data")
	run.Flags().StringVarP(&label, "label", "l", "", "label appended to the id")
	run.Flags().BoolVar(&encrypt, "encrypt", false, "encrypt with gpg (AGENTIC_BACKUP_PASSPHRASE) or age (AGENTIC_BACKUP_RECIPIENT)")
	run.Flags().IntVar(&pruneKeep, "prune-keep", 0, "after the run, keep only the newest N backups")
	run.Flags().StringVar(&pruneOlder, "prune-older", "", "after the run, remove backups older than this (e.g. 30d), beyond --prune-keep")
	_ = run.RegisterFlagCompletionFunc("scope", compScopes)

	list := &cobra.Command{
		Use:     "list",
		Short:   "List backups, newest first",
		Example: "  agentic backup list\n  agentic backup list --json | jq -r '.[0].id'",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			es, err := backup.List()
			if err != nil {
				return err
			}
			if e.JSON {
				return e.PrintJSON(es)
			}
			if len(es) == 0 {
				fmt.Fprintln(e.Out, e.St.Dim.Render("no backups yet (agentic backup run)"))
				return nil
			}
			now := time.Now()
			rows := make([][]string, 0, len(es))
			for _, b := range es {
				rows = append(rows, []string{b.ID, BackupAge(b.Time, now), fmt.Sprint(b.Files), humanBytes(b.Size),
					orNone(b.Encrypted), strings.Join(b.Scopes, " ")})
			}
			printTable(e, []string{"ID", "AGE", "FILES", "SIZE", "ENC", "SCOPES"}, rows, map[int]bool{2: true, 3: true})
			return nil
		},
	}

	var noPrompt bool
	verify := &cobra.Command{
		Use:               "verify <id>",
		Short:             "Check a backup's sha256 and that every entry reads back cleanly",
		Example:           "  agentic backup verify latest\n  agentic backup verify 20261225-030000 --json",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: compBackupIDs,
		RunE: func(_ *cobra.Command, args []string) error {
			v, err := backup.Verify(args[0], backup.VerifyOptions{NoPrompt: noPrompt})
			if err != nil {
				return err
			}
			if e.JSON {
				if err := e.PrintJSON(v); err != nil {
					return err
				}
			} else if v.OK {
				msg := fmt.Sprintf("%d files", v.Files)
				if v.Note != "" {
					msg = v.Note
				}
				fmt.Fprintf(e.Out, "%s %s  %s\n", e.St.Accent.Bold(true).Render("ok"), v.ID, e.St.Dim.Render(msg))
			} else {
				fmt.Fprintf(e.Out, "%s %s  %s\n", e.St.Danger.Bold(true).Render("FAILED"), v.ID, v.Error)
			}
			if !v.OK {
				return errors.New("verification failed")
			}
			return nil
		},
	}
	verify.Flags().BoolVar(&noPrompt, "no-prompt", false, "encrypted without a key in the env: check the checksum only")

	var ro backup.RestoreOptions
	restore := &cobra.Command{
		Use:   "restore <id>",
		Short: "Restore a backup in place (undo point first) or into a directory (--to)",
		Long: "Verifies the checksum, extracts into a private staging dir (rejecting absolute paths, '..',\n" +
			"entries outside their scope, hardlinks, devices and writes through symlinks), then writes.\n" +
			"In place: harness scopes go through snapshot restore semantics (pre-restore snapshot,\n" +
			"atomic writes); sessions/data scopes get a pre-restore backup first. --exact also removes\n" +
			"files of the scope the backup lacks (never secrets, never backups/). The undo command is printed.",
		Example: "  agentic backup restore latest --to /tmp/restore     # inspect first\n" +
			"  agentic backup restore 20261225-030000 --scope harness --dry-run\n" +
			"  agentic backup restore 20261225-030000 --scope sessions",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: compBackupIDs,
		RunE: func(_ *cobra.Command, args []string) error {
			r, err := backup.Restore(args[0], ro)
			if err != nil {
				return err
			}
			if e.JSON {
				return e.PrintJSON(r)
			}
			fmt.Fprint(e.Out, renderRestore(e, r))
			return nil
		},
	}
	restore.Flags().StringArrayVarP(&ro.Scopes, "scope", "s", nil, "restore only these scopes (spec or kind: harness, sessions, data)")
	restore.Flags().StringVar(&ro.To, "to", "", "write into DIR/<scope>/ instead of in place")
	restore.Flags().BoolVarP(&ro.DryRun, "dry-run", "n", false, "print the plan, change nothing")
	restore.Flags().BoolVar(&ro.Exact, "exact", false, "also remove files of the scope the backup lacks")
	_ = restore.RegisterFlagCompletionFunc("scope", compScopes)
	_ = restore.MarkFlagDirname("to")

	var po backup.PruneOptions
	var olderThan string
	prune := &cobra.Command{
		Use:     "prune",
		Short:   "Delete old backups (the newest N always stay; the newest one is never removed)",
		Example: "  agentic backup prune --keep 14 --dry-run\n  agentic backup prune --keep 7 --older-than 30d",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			var err error
			if po.OlderThan, err = backup.ParseAge(olderThan); err != nil {
				return err
			}
			gone, err := backup.Prune(po)
			if err != nil {
				return err
			}
			if e.JSON {
				return e.PrintJSON(map[string]any{"dry_run": po.DryRun, "removed": idsOf(gone)})
			}
			verb := "removed"
			if po.DryRun {
				verb = "would remove"
			}
			for _, b := range gone {
				fmt.Fprintf(e.Out, "  %s %s\n", e.St.Danger.Render(verb), b.ID)
			}
			fmt.Fprintln(e.Out, e.St.Dim.Render(fmt.Sprintf("%s %d backups", verb, len(gone))))
			return nil
		},
	}
	prune.Flags().IntVarP(&po.Keep, "keep", "k", 0, "backups to keep regardless of age")
	prune.Flags().StringVar(&olderThan, "older-than", "", "remove backups older than this (30d, 2w, 36h), beyond --keep")
	prune.Flags().BoolVarP(&po.DryRun, "dry-run", "n", false, "list what would be removed")

	cmd.AddCommand(run, list, verify, restore, scheduleCmd(e), prune)
	return cmd
}

func scheduleCmd(e *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "schedule",
		Short: "Scheduled backups: systemd user timer (or a crontab line without systemctl)",
	}
	var s backup.Schedule
	var scopes []string
	install := &cobra.Command{
		Use:   "install",
		Short: "Write ~/.config/systemd/user/agentic-backup.{service,timer} and enable the timer",
		Long: "The service runs this binary's `backup run` with the given scopes and --prune-keep.\n" +
			"For --encrypt, put AGENTIC_BACKUP_PASSPHRASE (or _RECIPIENT) into ~/.config/agentic/backup.env\n" +
			"(mode 0600); it is never written into the unit. Without systemctl, a crontab line is printed.",
		Example: "  agentic backup schedule install\n  agentic backup schedule install --every weekly --scope harness:claude-code --scope data\n" +
			"  agentic backup schedule install --every 'Mon..Fri 12:30' --prune-keep 30",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			ss, err := resolveScopes(e, scopes)
			if err != nil {
				return err
			}
			s.Scopes = nil
			for _, sc := range ss {
				s.Scopes = append(s.Scopes, sc.String())
			}
			if s.Exe, err = BackupExe(); err != nil {
				return err
			}
			r, err := backup.Install(s, BackupRunner)
			if err != nil {
				return err
			}
			if e.JSON {
				return e.PrintJSON(r)
			}
			if r.Mode == "cron" {
				fmt.Fprintln(e.Out, e.St.Dim.Render(r.Note))
				fmt.Fprintln(e.Out, r.CronLine)
				return nil
			}
			fmt.Fprintf(e.Out, "%s %s (%s)\n", e.St.Accent.Bold(true).Render("scheduled"), backup.TimerName, r.OnCalendar)
			fmt.Fprintln(e.Out, e.St.Dim.Render("  "+r.Service+"\n  "+r.Timer))
			fmt.Fprintln(e.Out, e.St.Dim.Render("  runs: "+strings.Join(append([]string{s.Exe}, s.Args()...), " ")))
			return nil
		},
	}
	install.Flags().StringVar(&s.Every, "every", "daily", "hourly | daily | weekly | monthly | a systemd OnCalendar expression")
	install.Flags().StringArrayVarP(&scopes, "scope", "s", nil, "scope to back up (repeatable; default as in `backup run`)")
	install.Flags().IntVar(&s.PruneKeep, "prune-keep", 14, "keep the newest N backups after each run (0 = never prune)")
	install.Flags().BoolVar(&s.Encrypt, "encrypt", false, "encrypt scheduled backups (secrets from ~/.config/agentic/backup.env)")
	_ = install.RegisterFlagCompletionFunc("scope", compScopes)
	_ = install.RegisterFlagCompletionFunc("every", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return []string{"hourly", "daily", "weekly", "monthly"}, cobra.ShellCompDirectiveNoFileComp
	})

	remove := &cobra.Command{
		Use:     "remove",
		Short:   "Disable the timer and delete the units",
		Example: "  agentic backup schedule remove",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			r, err := backup.Remove(BackupRunner)
			if err != nil {
				return err
			}
			if e.JSON {
				return e.PrintJSON(r)
			}
			if r.Note != "" {
				fmt.Fprintln(e.Out, e.St.Dim.Render(r.Note))
			}
			fmt.Fprintf(e.Out, "%s %s\n", e.St.Danger.Render("removed"), backup.TimerName)
			return nil
		},
	}
	status := &cobra.Command{
		Use:     "status",
		Short:   "Show the installed schedule",
		Example: "  agentic backup schedule status --json",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			st, err := backup.Status(BackupRunner)
			if err != nil {
				return err
			}
			if e.JSON {
				return e.PrintJSON(st)
			}
			if !st.Installed {
				fmt.Fprintln(e.Out, e.St.Dim.Render("no schedule installed (agentic backup schedule install)"))
				return nil
			}
			rows := [][]string{{"timer", st.Timer}, {"every", st.OnCalendar}, {"runs", st.ExecStart}}
			if st.Systemctl {
				rows = append(rows, []string{"enabled", orNone(st.Enabled)}, []string{"active", orNone(st.Active)},
					[]string{"next", orNone(st.Next)})
			}
			printTable(e, []string{"", ""}, rows, nil)
			return nil
		},
	}
	cmd.AddCommand(install, remove, status)
	return cmd
}

func idsOf(es []backup.Entry) []string {
	out := make([]string, 0, len(es))
	for _, b := range es {
		out = append(out, b.ID)
	}
	return out
}

func orNone(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func renderRestore(e *Env, r backup.RestoreResult) string {
	s := e.St
	var b strings.Builder
	head := "restore " + r.ID
	if r.To != "" {
		head += " -> " + r.To
	}
	if r.DryRun {
		head += "  " + s.Highlight.Render(" dry run ")
	}
	fmt.Fprintln(&b, s.Title.Render(head))
	for _, p := range r.Parts {
		fmt.Fprintf(&b, "%s %s\n", s.Header.Render(p.Scope), s.Dim.Render("-> "+p.Target))
		for _, a := range p.Actions {
			op := fmt.Sprintf("%-6s", a.Op)
			switch a.Op {
			case "create", "update":
				op = s.Accent.Render(op)
			case "delete":
				op = s.Danger.Render(op)
			default:
				op = s.Dim.Render(op)
			}
			fmt.Fprintf(&b, "  %s %s\n", op, a.Path)
		}
		if p.Unchanged > 0 {
			fmt.Fprintln(&b, s.Dim.Render(fmt.Sprintf("  %d unchanged", p.Unchanged)))
		}
		if p.Undo != "" {
			fmt.Fprintf(&b, "  %s %s\n", s.Header.Render("undo:"), p.Undo)
		}
	}
	n := r.Changes()
	switch {
	case n == 0:
		fmt.Fprintln(&b, s.Dim.Render("nothing to change"))
	case r.DryRun:
		fmt.Fprintln(&b, s.Dim.Render(fmt.Sprintf("would change %d files; nothing written", n)))
	default:
		fmt.Fprintln(&b, s.Dim.Render(fmt.Sprintf("changed %d files", n)))
	}
	return b.String()
}

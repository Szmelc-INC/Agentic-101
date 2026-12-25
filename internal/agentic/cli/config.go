package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
	"github.com/Szmelc-INC/Agentic-101/internal/profile"
	"github.com/Szmelc-INC/Agentic-101/internal/snapshot"
)

func init() { Register(20, configCmd) }

type liveFile struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Mode     string `json:"mode"`
	SHA256   string `json:"sha256,omitempty"`
	Link     string `json:"link,omitempty"`
	Modified string `json:"modified"`
}

func configCmd(e *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Live harness config: list files, show one (secrets redacted), diff against a snapshot or profile",
		Long: "Read-only view of the config files a harness owns (see `agentic harness list -v`).\n" +
			"Credentials, keys, .env files and caches are never listed. The harness argument\n" +
			"is optional (default " + harness.Default + ").",
	}
	list := &cobra.Command{
		Use:               "list [harness]",
		Short:             "List the live config files (path, size, mode, short hash)",
		Example:           "  agentic config list\n  agentic config list claude-code --json | jq -r '.files[].path'",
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
			side, err := snapshot.LiveSide(h)
			if err != nil {
				return err
			}
			files := liveFiles(side)
			if e.JSON {
				return e.PrintJSON(map[string]any{"harness": h.Name, "files": files})
			}
			rows := make([][]string, 0, len(files))
			for _, f := range files {
				hash := f.SHA256
				if len(hash) > 12 {
					hash = hash[:12]
				}
				if f.Link != "" {
					hash = e.St.Dim.Render("-> " + f.Link)
				}
				rows = append(rows, []string{"~/" + f.Path, humanBytes(f.Size), f.Mode, hash})
			}
			fmt.Fprintf(e.Out, "%s %s\n", e.St.Title.Render(h.Name), e.St.Dim.Render(fmt.Sprintf("%d files", len(files))))
			printTable(e, []string{"PATH", "SIZE", "MODE", "SHA256"}, rows, map[int]bool{1: true})
			return nil
		},
	}
	show := &cobra.Command{
		Use:   "show [harness] [path]",
		Short: "Show the config paths, or one file's content with secret values redacted",
		Long: "Without a path: each config path and whether it exists. With a path (relative to\n" +
			"$HOME or to the harness dir, e.g. settings.json): the file's text with values of\n" +
			"keys/tokens/secrets replaced by <redacted>. Symlinks are shown, not followed.",
		Example: "  agentic config show\n  agentic config show claude-code CLAUDE.md\n  agentic config show rules/colors.md --json",
		Args:    cobra.MaximumNArgs(2),
		ValidArgsFunction: compHarnessThen(func(h harness.Harness, rest []string) []string {
			if len(rest) > 0 {
				return nil
			}
			side, err := snapshot.LiveSide(h)
			if err != nil {
				return nil
			}
			var out []string
			for p := range side.Entries {
				out = append(out, p)
			}
			return out
		}),
		RunE: func(_ *cobra.Command, args []string) error {
			h, rest, err := splitHarness(args)
			if err != nil {
				return err
			}
			if len(rest) == 0 {
				return showPaths(e, h)
			}
			if len(rest) > 1 {
				return fmt.Errorf("unexpected %q", rest[1])
			}
			return showFile(e, h, rest[0])
		},
	}
	diff := &cobra.Command{
		Use:   "diff [harness] [snapshot-id|latest|profile:<name>]",
		Short: "What changed in the live config since a snapshot (default latest) or vs a profile",
		Example: "  agentic config diff\n  agentic config diff claude-code 20261225-101500\n" +
			"  agentic config diff profile:work --json | jq '.changes[].path'",
		Args: cobra.MaximumNArgs(2),
		ValidArgsFunction: compHarnessThen(func(h harness.Harness, rest []string) []string {
			if len(rest) > 0 {
				return nil
			}
			out := append([]string{snapshot.Latest}, snapshotIDs(h)...)
			for _, p := range profile.Names(h) {
				out = append(out, "profile:"+p)
			}
			return out
		}),
		RunE: func(_ *cobra.Command, args []string) error {
			h, rest, err := splitHarness(args)
			if err != nil {
				return err
			}
			ref := snapshot.Latest
			if len(rest) > 1 {
				return fmt.Errorf("unexpected %q", rest[1])
			}
			if len(rest) == 1 {
				ref = rest[0]
			}
			var d snapshot.DiffResult
			if name, ok := strings.CutPrefix(ref, "profile:"); ok {
				d, err = profile.Diff(h, name, snapshot.Live)
			} else {
				d, err = snapshot.Diff(h, ref, snapshot.Live)
			}
			if err != nil {
				return err
			}
			return printDiff(e, d)
		},
	}
	cmd.AddCommand(list, show, diff)
	return cmd
}

func liveFiles(side snapshot.Side) []liveFile {
	home, _ := harness.Home()
	files := make([]liveFile, 0, len(side.Entries))
	for _, en := range sortedEntries(side.Entries) {
		f := liveFile{Path: en.Path, Size: en.Size, Mode: fmt.Sprintf("%04o", uint32(en.Mode)), SHA256: en.SHA256, Link: en.Link}
		if fi, err := os.Lstat(filepath.Join(home, filepath.FromSlash(en.Path))); err == nil {
			f.Modified = fi.ModTime().Local().Format("2006-01-02 15:04:05")
		}
		files = append(files, f)
	}
	return files
}

func sortedEntries(m map[string]snapshot.Entry) []snapshot.Entry {
	out := make([]snapshot.Entry, 0, len(m))
	for _, en := range m {
		out = append(out, en)
	}
	sortEntries(out)
	return out
}

func sortEntries(es []snapshot.Entry) {
	sort.Slice(es, func(i, j int) bool { return es[i].Path < es[j].Path })
}

func showPaths(e *Env, h harness.Harness) error {
	home, err := harness.Home()
	if err != nil {
		return err
	}
	files, err := h.Files(home)
	if err != nil {
		return err
	}
	type pathState struct {
		Path  string `json:"path"`
		State string `json:"state"` // file, dir, link, missing, excluded
		Files int    `json:"files"`
	}
	var out []pathState
	for _, p := range h.Paths {
		rel := strings.TrimSuffix(p, "/")
		ps := pathState{Path: p, State: "missing"}
		if h.Excluded(rel) {
			ps.State = "excluded"
		} else if fi, err := os.Lstat(filepath.Join(home, filepath.FromSlash(rel))); err == nil {
			switch {
			case fi.Mode()&os.ModeSymlink != 0:
				ps.State = "link"
			case fi.IsDir():
				ps.State = "dir"
			default:
				ps.State = "file"
			}
		}
		for _, f := range files {
			if f.Rel == rel || strings.HasPrefix(f.Rel, rel+"/") {
				ps.Files++
			}
		}
		out = append(out, ps)
	}
	if e.JSON {
		return e.PrintJSON(map[string]any{"harness": h.Name, "paths": out, "exclude": append(harness.HardExclusions(), h.Exclude...)})
	}
	rows := make([][]string, 0, len(out))
	for _, ps := range out {
		st := ps.State
		if st == "missing" || st == "excluded" {
			st = e.St.Dim.Render(st)
		}
		rows = append(rows, []string{"~/" + ps.Path, st, itoa(ps.Files)})
	}
	fmt.Fprintf(e.Out, "%s\n", e.St.Title.Render(h.Name))
	printTable(e, []string{"PATH", "STATE", "FILES"}, rows, map[int]bool{2: true})
	fmt.Fprintf(e.Out, "  %s %s\n", e.St.Dim.Render("never captured:"), strings.Join(harness.HardExclusions(), " "))
	return nil
}

// showFile prints one live config file; only files in the harness's live set
// (never excluded ones) can be shown.
func showFile(e *Env, h harness.Harness, arg string) error {
	home, err := harness.Home()
	if err != nil {
		return err
	}
	files, err := h.Files(home)
	if err != nil {
		return err
	}
	arg = strings.TrimPrefix(filepath.ToSlash(arg), "~/")
	var hit []harness.File
	for _, f := range files {
		if f.Rel == arg || strings.HasSuffix(f.Rel, "/"+arg) {
			hit = append(hit, f)
		}
	}
	switch {
	case len(hit) == 0:
		return fmt.Errorf("%s: not a %s config file (agentic config list %s)", arg, h.Name, h.Name)
	case len(hit) > 1:
		var ps []string
		for _, f := range hit {
			ps = append(ps, f.Rel)
		}
		return fmt.Errorf("%s is ambiguous: %s", arg, strings.Join(ps, ", "))
	}
	f := hit[0]
	type shown struct {
		Path    string `json:"path"`
		Size    int64  `json:"size"`
		Mode    string `json:"mode"`
		SHA256  string `json:"sha256,omitempty"`
		Link    string `json:"link,omitempty"`
		Text    bool   `json:"text"`
		Content string `json:"content,omitempty"` // secrets redacted
	}
	s := shown{Path: f.Rel, Size: f.Size, Mode: fmt.Sprintf("%04o", uint32(f.Mode.Perm())), Link: f.Link}
	if !f.IsLink() {
		b, err := os.ReadFile(f.Abs)
		if err != nil {
			return err
		}
		s.SHA256 = snapshot.HashBytes(b)
		if s.Text = snapshot.IsText(b); s.Text {
			s.Content = snapshot.Redact(string(b))
		}
	}
	if e.JSON {
		return e.PrintJSON(s)
	}
	fmt.Fprintf(e.Out, "%s %s\n", e.St.Header.Render("~/"+s.Path), e.St.Dim.Render(fmt.Sprintf("%s %s", s.Mode, humanBytes(s.Size))))
	switch {
	case s.Link != "":
		fmt.Fprintf(e.Out, "symlink -> %s\n", s.Link)
	case !s.Text:
		fmt.Fprintln(e.Out, e.St.Dim.Render("binary or larger than 64 KiB; not shown"))
	default:
		fmt.Fprint(e.Out, s.Content)
		if !strings.HasSuffix(s.Content, "\n") {
			fmt.Fprintln(e.Out)
		}
	}
	return nil
}

func printDiff(e *Env, d snapshot.DiffResult) error {
	if e.JSON {
		return e.PrintJSON(d)
	}
	fmt.Fprint(e.Out, RenderDiff(e, d))
	return nil
}

// RenderDiff is the text form of a DiffResult.
func RenderDiff(e *Env, d snapshot.DiffResult) string {
	s := e.St
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s %s %s\n", s.Title.Render(d.Harness), s.Silver.Render(d.A), s.Dim.Render("->"), s.Silver.Render(d.B))
	for _, c := range d.Changes {
		switch c.Status {
		case snapshot.Added:
			fmt.Fprintf(&b, "  %s %s\n", s.Accent.Render("+"), c.Path)
		case snapshot.Removed:
			fmt.Fprintf(&b, "  %s %s\n", s.Danger.Render("-"), c.Path)
		default:
			fmt.Fprintf(&b, "  %s %s  %s\n", s.Silver.Render("~"), c.Path, s.Dim.Render(changeWhat(c)))
		}
		if c.Note != "" {
			fmt.Fprintf(&b, "      %s\n", s.Dim.Render(c.Note))
		}
		for _, l := range strings.Split(strings.TrimRight(c.Diff, "\n"), "\n") {
			if l == "" {
				continue
			}
			switch {
			case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"), strings.HasPrefix(l, "@@"):
				l = s.Dim.Render(l)
			case strings.HasPrefix(l, "+"):
				l = s.Accent.Render(l)
			case strings.HasPrefix(l, "-"):
				l = s.Danger.Render(l)
			}
			fmt.Fprintf(&b, "      %s\n", l)
		}
	}
	add, rm, ch := d.Count()
	if add+rm+ch == 0 {
		fmt.Fprintf(&b, "  %s\n", s.Dim.Render(fmt.Sprintf("no differences (%d files)", d.Unchanged)))
	} else {
		fmt.Fprintf(&b, "%s\n", s.Dim.Render(fmt.Sprintf("%d added, %d removed, %d changed, %d unchanged", add, rm, ch, d.Unchanged)))
	}
	return b.String()
}

func changeWhat(c snapshot.Change) string {
	switch c.What {
	case "mode":
		return fmt.Sprintf("mode %04o -> %04o", uint32(c.A.Mode), uint32(c.B.Mode))
	case "link":
		return fmt.Sprintf("link %s -> %s", c.A.Link, c.B.Link)
	case "type":
		return "file <-> symlink"
	}
	return c.What
}

// Package cli is ctp's command line: watch, split, list, dump, config.
package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/config"
	"github.com/Szmelc-INC/Agentic-101/internal/tmux"
	"github.com/Szmelc-INC/Agentic-101/internal/transcript"
	"github.com/Szmelc-INC/Agentic-101/internal/tui"
)

// Version is set at build time with -ldflags "-X .../internal/cli.Version=v1.2.3".
var Version = "dev"

type globals struct {
	config  string
	noColor bool
	json    bool
	cfg     config.Config
}

var g globals

// Execute runs the root command.
func Execute() int {
	root := newRoot()
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, paint(lipgloss.NewStyle().Foreground(lipgloss.Color(g.cfg.Colors.Danger)).Bold(true), "error:"), err)
		return 1
	}
	return 0
}

func paint(s lipgloss.Style, text string) string {
	if g.noColor {
		return text
	}
	return s.Render(text)
}

func accent() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(g.cfg.Colors.Accent)).Bold(true)
}
func dim() lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(g.cfg.Colors.Dim)) }
func silver() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(g.cfg.Colors.Muted))
}

const helpTemplate = `{{with (or .Long .Short)}}{{. | trimTrailingWhitespaces}}

{{end}}{{heading "Usage"}}
  {{if .Runnable}}{{cmdName .UseLine}}{{end}}{{if .HasAvailableSubCommands}}{{if .Runnable}}
  {{end}}{{cmdName .CommandPath}} <command>{{end}}{{if gt (len .Aliases) 0}}

{{heading "Aliases"}}
  {{.NameAndAliases}}{{end}}{{if .HasExample}}

{{heading "Examples"}}
{{.Example}}{{end}}{{if .HasAvailableSubCommands}}

{{heading "Commands"}}{{range .Commands}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{cmdName (rpad .Name .NamePadding)}} {{.Short}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

{{heading "Flags"}}
{{flags .LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

{{heading "Global flags"}}
{{flags .InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableSubCommands}}

{{dimmed (printf "Run '%s <command> --help' for more." .CommandPath)}}{{end}}
`

func colorHelpFuncs() {
	cobra.AddTemplateFunc("heading", func(s string) string { return paint(accent(), s) })
	cobra.AddTemplateFunc("cmdName", func(s string) string { return paint(silver(), s) })
	cobra.AddTemplateFunc("dimmed", func(s string) string { return paint(dim(), s) })
	cobra.AddTemplateFunc("flags", func(s string) string {
		// Colour the flag names (the part before the description).
		var out []string
		for _, line := range strings.Split(s, "\n") {
			t := strings.TrimLeft(line, " ")
			if strings.HasPrefix(t, "-") {
				ind := line[:len(line)-len(t)]
				if i := strings.Index(t, "   "); i > 0 {
					line = ind + paint(silver(), t[:i]) + t[i:]
				} else {
					line = ind + paint(silver(), t)
				}
			}
			out = append(out, line)
		}
		return strings.Join(out, "\n")
	})
}

func newRoot() *cobra.Command {
	root := &cobra.Command{
		Use:   "ctp",
		Short: "Claude teleprompter: Claude Code's narration in a strip above the session",
		Long: "ctp (Claude teleprompter) follows a Claude Code session transcript and shows\n" +
			"the short narration Claude writes between tool calls in a pinned strip,\n" +
			"one entry at a time, so you can read it at your own pace.\n\n" +
			"`ctp split -- [claude args]` runs Claude in tmux with the strip on top.",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			return setup()
		},
	}
	root.PersistentFlags().StringVar(&g.config, "config", "", "config file (default "+config.Path()+")")
	root.PersistentFlags().BoolVar(&g.noColor, "no-color", false, "disable colors (also NO_COLOR)")
	root.PersistentFlags().BoolVar(&g.json, "json", false, "machine-readable output where supported")

	// Colors in --help need the config before PersistentPreRun runs.
	cobra.OnInitialize(func() { _ = setup() })
	colorHelpFuncs()
	root.SetHelpTemplate(helpTemplate)
	root.SetUsageTemplate(helpTemplate)
	root.CompletionOptions.HiddenDefaultCmd = false

	root.AddCommand(newWatch(), newSplit(), newList(), newDump(), newConfig(), newUnbind(), newVersion())
	return root
}

var setupDone bool

func setup() error {
	if setupDone {
		return nil
	}
	setupDone = true
	if os.Getenv("NO_COLOR") != "" {
		g.noColor = true
	}
	path := g.config
	if path == "" {
		path = config.Path()
	}
	cfg, err := config.Load(path)
	g.cfg = cfg
	if g.noColor {
		lipgloss.SetColorProfile(termenv.Ascii)
	}
	if err != nil {
		return fmt.Errorf("config %s: %w", path, err)
	}
	return nil
}

// ---------- watch ----------

type watchFlags struct {
	session, cwd  string
	wait, follow  bool
	since         int64
	rows          int
	subagents     bool
	noFinal, noMD bool
}

func (w *watchFlags) bind(c *cobra.Command) {
	c.Flags().StringVarP(&w.session, "session", "s", "", "session id or transcript path (default: newest in --cwd)")
	c.Flags().StringVarP(&w.cwd, "cwd", "C", "", "working directory of the Claude session (default: current)")
	c.Flags().IntVarP(&w.rows, "rows", "r", 0, "text rows (default from config)")
	c.Flags().BoolVar(&w.subagents, "subagents", false, "include subagent narration")
	c.Flags().BoolVar(&w.noFinal, "no-final", false, "skip final answers")
	c.Flags().BoolVar(&w.noMD, "no-markdown", false, "show plain text instead of rendered markdown")
}

func (w *watchFlags) apply() {
	if w.rows > 0 {
		g.cfg.Rows = w.rows
	}
	if w.subagents {
		g.cfg.Subagents = true
	}
	if w.noFinal {
		g.cfg.Final = false
	}
	if w.noMD {
		g.cfg.Markdown = false
	}
	if w.cwd == "" {
		w.cwd, _ = os.Getwd()
	}
}

func newWatch() *cobra.Command {
	var w watchFlags
	c := &cobra.Command{
		Use:   "watch",
		Short: "Run the strip in this terminal",
		Long:  "Run the teleprompter strip in this terminal, following a Claude Code transcript.",
		Example: "  ctp watch                      # newest session of this directory\n" +
			"  ctp watch --wait               # wait for the next session that starts here\n" +
			"  ctp watch -s 354449e6-71ec-…   # a given session",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			w.apply()
			src := tui.Source{Cwd: w.cwd, Session: w.session, Wait: w.wait, Follow: w.follow}
			if w.wait {
				src.Start = time.Now()
				if w.since > 0 {
					src.Start = time.Unix(w.since, 0)
				}
			}
			return tui.Run(g.cfg, src, g.noColor)
		},
	}
	w.bind(c)
	c.Flags().BoolVarP(&w.wait, "wait", "w", false, "follow the first transcript written after start (or --since)")
	c.Flags().Int64Var(&w.since, "since", 0, "with --wait: unix time to count from")
	c.Flags().BoolVarP(&w.follow, "follow", "f", false, "keep switching to the newest transcript of --cwd")
	return c
}

// ---------- split ----------

func forwardKeys() []tmux.Binding {
	k := g.cfg.Keys
	return []tmux.Binding{{Key: k.Prev, Forward: "k"}, {Key: k.Next, Forward: "j"}, {Key: k.Live, Forward: "g"}, {Key: k.Toggle, Forward: "z"}}
}

func newSplit() *cobra.Command {
	var w watchFlags
	var noKeys bool
	c := &cobra.Command{
		Use:   "split [-- claude args...]",
		Short: "Run Claude in tmux with the strip on top",
		Long: "Split the tmux window: the teleprompter strip on top, Claude Code below.\n" +
			"Outside tmux, ctp starts a private tmux (own socket, no status bar) that\n" +
			"looks like a plain split of your terminal. When Claude exits the\n" +
			"strip closes. Global tmux keys (config tmux_keys) steer the strip from the\n" +
			"Claude pane; in windows without a strip they pass through unchanged.",
		Example: "  ctp split\n  ctp split -- --model opus --resume\n  ctp split --rows 5 --no-keys",
		RunE: func(cmd *cobra.Command, args []string) error {
			w.apply()
			self, err := os.Executable()
			if err != nil {
				return err
			}
			if !tmux.Inside() {
				tm, err := exec.LookPath("tmux")
				if err != nil {
					return errors.New("tmux not found: install tmux or use `ctp watch` in a second terminal")
				}
				// A private, invisible tmux: own socket and config, so the
				// person's tmux (if any) is untouched and nothing but the two
				// panes shows.
				conf, err := tmux.WriteConfig(g.cfg.Colors.Line, g.cfg.TmuxExtra)
				if err != nil {
					return err
				}
				argv := []string{"tmux", "-L", tmux.Socket, "-f", conf, "new-session", "-s", fmt.Sprintf("ctp-%d", os.Getpid()), "-c", w.cwd, self}
				argv = append(argv, os.Args[1:]...)
				return syscall.Exec(tm, argv, os.Environ())
			}
			watchArgv := []string{self, "watch", "--wait", "--since", strconv.FormatInt(time.Now().Unix()-2, 10), "--cwd", w.cwd, "--rows", strconv.Itoa(g.cfg.Rows)}
			if g.config != "" {
				watchArgv = append(watchArgv, "--config", g.config)
			}
			if g.noColor {
				watchArgv = append(watchArgv, "--no-color")
			}
			if g.cfg.Subagents {
				watchArgv = append(watchArgv, "--subagents")
			}
			if !g.cfg.Final {
				watchArgv = append(watchArgv, "--no-final")
			}
			if !g.cfg.Markdown {
				watchArgv = append(watchArgv, "--no-markdown")
			}
			here := tmux.Pane()
			strip, err := tmux.SplitAbove(here, g.cfg.Rows+1, w.cwd, watchArgv)
			if err != nil {
				return err
			}
			_ = tmux.SetWindowPane(here, strip)
			if !noKeys {
				if err := tmux.Bind(forwardKeys()); err != nil {
					fmt.Fprintln(os.Stderr, "ctp: key bindings:", err)
				}
			}
			defer func() {
				_ = tmux.UnsetWindowPane(here)
				_ = tmux.KillPane(strip)
			}()
			parts := strings.Fields(g.cfg.Claude)
			child := exec.Command(parts[0], append(parts[1:], args...)...)
			child.Dir = w.cwd
			child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
			// Tells the teleprompter mod (if installed) that the strip is on
			// top already, so it hides its own band above the prompt.
			child.Env = append(os.Environ(), "CTP_STRIP=1")
			// Ctrl+C belongs to Claude; ctp waits and cleans up.
			signal.Ignore(os.Interrupt, syscall.SIGQUIT)
			err = child.Run()
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return nil // Claude's own exit status is not ctp's error
			}
			return err
		},
	}
	w.bind(c)
	c.Flags().BoolVar(&noKeys, "no-keys", false, "do not install the global tmux keys")
	return c
}

func newUnbind() *cobra.Command {
	return &cobra.Command{
		Use:   "unbind",
		Short: "Remove the global tmux keys `split` installed",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := tmux.Unbind(forwardKeys()); err != nil {
				return err
			}
			fmt.Println("tmux keys removed")
			return nil
		},
	}
}

// ---------- list / dump ----------

func table(w io.Writer, head []string, rows [][]string) {
	width := make([]int, len(head))
	for i, h := range head {
		width[i] = lipgloss.Width(h)
	}
	for _, r := range rows {
		for i, c := range r {
			if n := lipgloss.Width(c); n > width[i] {
				width[i] = n
			}
		}
	}
	line := func(cells []string, style func(string) string) {
		var b strings.Builder
		for i, c := range cells {
			pad := width[i] - lipgloss.Width(c)
			if i == len(cells)-1 {
				pad = 0
			}
			b.WriteString(style(c) + strings.Repeat(" ", pad))
			if i < len(cells)-1 {
				b.WriteString("  ")
			}
		}
		fmt.Fprintln(w, strings.TrimRight(b.String(), " "))
	}
	line(head, func(s string) string { return paint(accent(), s) })
	for _, r := range rows {
		line(r, func(s string) string { return s })
	}
}

func human(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0fK", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%dB", n)
}

func newList() *cobra.Command {
	var cwd string
	c := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List Claude sessions of a directory",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cwd == "" {
				cwd, _ = os.Getwd()
			}
			dir := transcript.ProjectDir(cwd)
			ss, err := transcript.ListSessions(dir)
			if err != nil {
				return err
			}
			if g.json {
				return json.NewEncoder(os.Stdout).Encode(ss)
			}
			if len(ss) == 0 {
				fmt.Println(paint(dim(), "no sessions in "+dir))
				return nil
			}
			rows := make([][]string, len(ss))
			for i, s := range ss {
				rows[i] = []string{s.ID, s.Modified.Local().Format("2006-01-02 15:04"), human(s.Size)}
			}
			table(os.Stdout, []string{"SESSION", "MODIFIED", "SIZE"}, rows)
			return nil
		},
	}
	c.Flags().StringVarP(&cwd, "cwd", "C", "", "working directory (default: current)")
	return c
}

func newDump() *cobra.Command {
	var w watchFlags
	var md bool
	c := &cobra.Command{
		Use:   "dump",
		Short: "Print a session's narration",
		Example: "  ctp dump                 # newest session here, as a table\n" +
			"  ctp dump --md > log.md   # as markdown\n  ctp dump --json | jq .",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			w.apply()
			path, err := transcript.Resolve(w.session, w.cwd)
			if err != nil {
				return fmt.Errorf("no session found for %s", w.cwd)
			}
			es, err := transcript.ReadAll(path, transcript.Options{Subagents: g.cfg.Subagents, Final: g.cfg.Final})
			if err != nil {
				return err
			}
			switch {
			case g.json:
				if es == nil {
					es = []transcript.Entry{}
				}
				return json.NewEncoder(os.Stdout).Encode(es)
			case md:
				fmt.Print(tui.Markdown(es))
				return nil
			}
			rows := make([][]string, len(es))
			for i, e := range es {
				tools := strings.Join(e.Tools, ",")
				text := strings.ReplaceAll(e.Text, "\n", " ")
				if len([]rune(text)) > 90 {
					text = string([]rune(text)[:89]) + "…"
				}
				rows[i] = []string{strconv.Itoa(e.ID), e.Time.Local().Format("15:04:05"), tools, text}
			}
			table(os.Stdout, []string{"#", "TIME", "TOOLS", "TEXT"}, rows)
			return nil
		},
	}
	w.bind(c)
	c.Flags().BoolVar(&md, "md", false, "print markdown")
	return c
}

// ---------- config / version ----------

func newConfig() *cobra.Command {
	c := &cobra.Command{Use: "config", Short: "Show or create the config file"}
	path := func() string {
		if g.config != "" {
			return g.config
		}
		return config.Path()
	}
	c.AddCommand(&cobra.Command{
		Use: "path", Short: "Print the config file path", Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) { fmt.Println(path()) },
	}, &cobra.Command{
		Use: "show", Short: "Print the effective config", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			e := json.NewEncoder(os.Stdout)
			e.SetIndent("", "  ")
			return e.Encode(g.cfg)
		},
	}, &cobra.Command{
		Use: "init", Short: "Write the default config (never overwrites)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := config.WriteDefault(path()); err != nil {
				return err
			}
			fmt.Println(path())
			return nil
		},
	})
	return c
}

func newVersion() *cobra.Command {
	return &cobra.Command{
		Use: "version", Short: "Print the version", Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			if g.json {
				_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"version": Version})
				return
			}
			fmt.Println("ctp", Version)
		},
	}
}

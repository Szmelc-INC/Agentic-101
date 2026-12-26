package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/Szmelc-INC/Agentic-101/internal/zcode"
)

func init() { Register(95, zcodeCmd) }

func zcodeCmd(e *Env) *cobra.Command {
	var bin string
	cmd := &cobra.Command{
		Use:   "zcode",
		Short: "Drive the ZCode agent CLI headless (app-server NDJSON): run a prompt, read usage",
		Long: "Talks to `zcode app-server` over stdio: session/create -> subscribe -> send -> events ->\n" +
			"final JSON, and reads the session/usage token meter. The server asks its client for\n" +
			"account auth, so a run needs an API key in the --api-key-env variable (see docs/agentic-zcode.md).",
		Example: "  agentic zcode run --json \"say hi\"\n  agentic zcode sessions --limit 5\n  agentic zcode usage sess_...",
		Args:    cobra.NoArgs,
		RunE:    func(c *cobra.Command, _ []string) error { return c.Help() },
	}
	cmd.PersistentFlags().StringVar(&bin, "zcode-bin", "", "zcode command (default $ZCODE_BIN, else zcode on PATH)")
	cmd.AddCommand(zcodeRunCmd(e, &bin), zcodeUsageCmd(e, &bin), zcodeSessionsCmd(e, &bin))
	return cmd
}

func zcodeRunCmd(e *Env, bin *string) *cobra.Command {
	var (
		model, mode, cwd, keyEnv, thought string
		timeout                           time.Duration
		allow, deny                       []string
		stream                            bool
	)
	c := &cobra.Command{
		Use:   "run [prompt...]",
		Short: "Send one prompt in a new ZCode session and print the result (stdin when no prompt or -)",
		Long: "Creates a session in --cwd, sends the prompt with an explicit model selection, waits for\n" +
			"turn.completed or turn.failed and prints the response (or the result JSON with --json).\n" +
			"Permission requests are denied unless the tool is in --allow-tool; other client callbacks\n" +
			"get method-not-found, which makes the server use its defaults. Exit 1 unless result_type\n" +
			"is success. A real run spends model quota and adds a session to ZCode history.",
		Example: "  agentic zcode run \"list the files here\" --allow-tool Read,Glob\n" +
			"  echo \"explain main.go\" | agentic zcode run --json --model account:zai-individual-coding-plan/GLM-5.3",
		RunE: func(cmd *cobra.Command, args []string) error {
			m, err := zcode.ParseModel(model)
			if err != nil {
				return err
			}
			if !slices.Contains(zcode.Modes, mode) {
				return fmt.Errorf("--mode %q: want one of %s", mode, strings.Join(zcode.Modes, ", "))
			}
			prompt, err := promptFrom(args, cmd.InOrStdin())
			if err != nil {
				return err
			}
			dir, err := filepath.Abs(cwd)
			if err != nil {
				return err
			}
			if st, err := os.Stat(dir); err != nil || !st.IsDir() {
				return fmt.Errorf("--cwd %s: not a directory", dir)
			}
			opt := zcode.RunOptions{Workspace: dir, Mode: mode, Model: m, Prompt: prompt, Timeout: timeout,
				AllowTools: allow, DenyTools: deny, Thought: thought}
			if keyEnv != "" {
				opt.APIKey = os.Getenv(keyEnv)
			}
			if stream {
				opt.OnEvent = streamEvent(e.Err)
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()
			var (
				ss  *zcode.Session
				res *zcode.Result
			)
			err = zcode.With(ctx, zcode.Bin(*bin), dir, func(c *zcode.Conn) { ss = zcode.NewSession(c, opt) },
				func(*zcode.Conn) error {
					var rerr error
					res, rerr = ss.Run(ctx)
					return rerr
				})
			if res == nil { // the server never started
				res = &zcode.Result{Provider: m.ProviderID, Model: m.ModelID, Mode: opt.Mode, Workspace: dir,
					Error: &zcode.ErrorInfo{Stage: "start", Message: err.Error()}}
			}
			if e.JSON {
				if perr := e.PrintJSON(res); perr != nil {
					return perr
				}
			} else {
				printRun(e, res, stream)
			}
			return err
		},
	}
	f := c.Flags()
	f.StringVar(&model, "model", zcode.DefaultModel, "providerId/modelId")
	f.StringVar(&mode, "mode", "guarded", "session mode: "+strings.Join(zcode.Modes, "|"))
	f.StringVar(&cwd, "cwd", ".", "workspace directory of the session")
	f.DurationVar(&timeout, "timeout", 10*time.Minute, "give up (session/stop) after this long")
	f.StringSliceVar(&allow, "allow-tool", nil, "tool names whose permission requests are allowed (* = all)")
	f.StringSliceVar(&deny, "deny-tool", nil, "tool names hidden from the model (send toolDenylist)")
	f.StringVar(&keyEnv, "api-key-env", "ZCODE_API_KEY", "env var with the API key given to the server for model auth")
	f.StringVar(&thought, "thought-level", "", "reasoning level set at session/create (model dependent)")
	f.BoolVar(&stream, "stream", false, "stream text deltas and tool calls to stderr while the turn runs")
	_ = c.RegisterFlagCompletionFunc("mode", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return zcode.Modes, cobra.ShellCompDirectiveNoFileComp
	})
	return c
}

func promptFrom(args []string, in io.Reader) (string, error) {
	p := strings.TrimSpace(strings.Join(args, " "))
	if p == "" || p == "-" {
		if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
			return "", errors.New("no prompt: pass it as arguments or on stdin")
		}
		b, err := io.ReadAll(in)
		if err != nil {
			return "", err
		}
		p = strings.TrimSpace(string(b))
	}
	if p == "" {
		return "", errors.New("empty prompt")
	}
	return p, nil
}

// streamEvent prints text deltas and scheduled tools as they arrive.
func streamEvent(w io.Writer) func(zcode.Event) {
	return func(ev zcode.Event) {
		var p struct {
			Field    string `json:"field"`
			Delta    string `json:"delta"`
			Kind     string `json:"kind"`
			ToolName string `json:"toolName"`
		}
		_ = json.Unmarshal(ev.Payload, &p)
		switch {
		case ev.Type == "part.delta" && (p.Field == "" || p.Field == "text"):
			fmt.Fprint(w, p.Delta)
		case ev.Type == "tool.updated" && p.Kind == "scheduled":
			fmt.Fprintf(w, "\n[tool %s]\n", p.ToolName)
		}
	}
}

func printRun(e *Env, r *zcode.Result, streamed bool) {
	s := e.St
	if r.Response != "" && !streamed {
		fmt.Fprintln(e.Out, r.Response)
	} else if streamed {
		fmt.Fprintln(e.Err)
	}
	parts := []string{}
	if r.SessionID != "" {
		parts = append(parts, r.SessionID)
	}
	parts = append(parts, r.Model)
	if r.ResultType != "" {
		parts = append(parts, r.ResultType)
	}
	if r.Usage != nil {
		parts = append(parts, fmt.Sprintf("%d tok (in %d, out %d)", r.Usage.TotalTokens, r.Usage.InputTokens, r.Usage.OutputTokens))
	} else if r.TurnTokens > 0 {
		parts = append(parts, fmt.Sprintf("%d tok", r.TurnTokens))
	}
	parts = append(parts, fmt.Sprintf("tools %d", r.ToolCalls))
	if n := len(r.PermissionDenials); n > 0 {
		names := make([]string, n)
		for i, d := range r.PermissionDenials {
			names[i] = d.Tool
		}
		parts = append(parts, "denied "+strings.Join(names, ","))
	}
	parts = append(parts, (time.Duration(r.DurationMS) * time.Millisecond).Round(100*time.Millisecond).String())
	fmt.Fprintln(e.Err, s.Dim.Render(strings.Join(parts, " · ")))
	if r.Error != nil {
		msg := r.Error.Stage + ": " + r.Error.Message
		if r.Error.Code != 0 {
			msg += fmt.Sprintf(" [%d]", r.Error.Code)
		}
		fmt.Fprintln(e.Err, s.Danger.Render(msg))
	}
}

func zcodeUsageCmd(e *Env, bin *string) *cobra.Command {
	return &cobra.Command{
		Use:     "usage <session-id>",
		Short:   "Token meter of a stored ZCode session (session/usage; no model tokens)",
		Long:    "Prints the token totals of a stored session. Exit 1 when ZCode has no session with that id.",
		Example: "  agentic zcode usage sess_... --json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var u *zcode.Usage
			err := zcode.With(cmd.Context(), zcode.Bin(*bin), ".", nil, func(c *zcode.Conn) error {
				ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
				defer cancel()
				var err error
				u, err = zcode.StoredUsage(ctx, c, args[0])
				return err
			})
			if err != nil {
				return err
			}
			if e.JSON {
				return e.PrintJSON(u)
			}
			rows := [][]string{
				{"total", fmt.Sprint(u.TotalTokens)}, {"input", fmt.Sprint(u.InputTokens)},
				{"output", fmt.Sprint(u.OutputTokens)}, {"reasoning", fmt.Sprint(u.ReasoningTokens)},
				{"cache write", fmt.Sprint(u.CacheCreationTokens)}, {"cache read", fmt.Sprint(u.CacheReadTokens)},
				{"model requests", fmt.Sprint(u.ModelRequests)}, {"model errors", fmt.Sprint(u.ModelErrors)},
			}
			fmt.Fprint(e.Out, e.St.Table([]string{"TOKENS", args[0]}, rows, map[int]bool{1: true}))
			return nil
		},
	}
}

func zcodeSessionsCmd(e *Env, bin *string) *cobra.Command {
	var limit int
	c := &cobra.Command{
		Use:     "sessions",
		Short:   "Stored ZCode sessions, newest first (session/list; read-only)",
		Example: "  agentic zcode sessions --limit 5\n  agentic zcode sessions --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var l []zcode.SessionInfo
			err := zcode.With(cmd.Context(), zcode.Bin(*bin), ".", nil, func(c *zcode.Conn) error {
				ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
				defer cancel()
				var err error
				l, err = zcode.ListSessions(ctx, c, limit)
				return err
			})
			if err != nil {
				return err
			}
			if limit > 0 && len(l) > limit {
				l = l[:limit]
			}
			if e.JSON {
				return e.PrintJSON(l)
			}
			rows := make([][]string, len(l))
			for i, s := range l {
				rows[i] = []string{s.SessionID, s.Status, s.Mode, stamp(s.UpdatedAt), clip(s.Title, 40)}
			}
			fmt.Fprint(e.Out, e.St.Table([]string{"SESSION", "STATUS", "MODE", "UPDATED", "TITLE"}, rows, nil))
			return nil
		},
	}
	c.Flags().IntVar(&limit, "limit", 20, "show at most N sessions (0 = all)")
	return c
}

// stamp renders a ms epoch (number) or an RFC 3339 string as local time.
func stamp(v any) string {
	switch t := v.(type) {
	case float64:
		return time.UnixMilli(int64(t)).Local().Format("2006-01-02 15:04")
	case string:
		if p, err := time.Parse(time.RFC3339Nano, t); err == nil {
			return p.Local().Format("2006-01-02 15:04")
		}
		return t
	}
	return "-"
}

func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return string(r)
}

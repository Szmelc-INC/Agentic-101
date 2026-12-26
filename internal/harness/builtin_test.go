package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuiltinRegistered(t *testing.T) {
	want := []string{"aider", "claude-code", "codex", "gemini-cli", "opencode", "szmelc-code"}
	got := Names()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("Names()=%v, want %v", got, want)
	}
	for _, n := range got {
		h, _ := Get(n)
		if h.Bin == "" || h.Docs == "" || len(h.Install) == 0 || len(h.Paths) == 0 || h.Detect == nil {
			t.Errorf("%s: incomplete definition %+v", n, h)
		}
		for _, m := range h.Install {
			if strings.Contains(m.Command, "sudo") || m.ID == "" || m.Needs == "" {
				t.Errorf("%s: bad install method %+v", n, m)
			}
		}
	}
}

func TestBuiltinPaths(t *testing.T) {
	tests := map[string][]string{
		"codex":       {".codex/config.toml", ".codex/AGENTS.md", ".codex/prompts/", ".codex/skills/", ".codex/rules/"},
		"gemini-cli":  {".gemini/settings.json", ".gemini/GEMINI.md", ".gemini/commands/", ".gemini/extensions/"},
		"opencode":    {".config/opencode/opencode.json", ".config/opencode/opencode.jsonc", ".config/opencode/AGENTS.md", ".config/opencode/agents/", ".config/opencode/commands/"},
		"aider":       {".aider.conf.yml", ".aider.model.settings.yml", ".aider.model.metadata.json"},
		"szmelc-code": {".szmelc/profiles/"},
	}
	for name, paths := range tests {
		h, err := Get(name)
		if err != nil {
			t.Fatal(err)
		}
		set := map[string]bool{}
		for _, p := range h.Paths {
			set[p] = true
			if strings.HasPrefix(p, "/") || strings.Contains(p, "..") {
				t.Errorf("%s: path %q not relative", name, p)
			}
		}
		for _, p := range paths {
			if !set[p] {
				t.Errorf("%s lacks path %q", name, p)
			}
		}
	}
}

// secretFiles are credential/history/volatile names per harness, planted both
// at the top of a listed root and nested inside it.
var secretFiles = map[string][]string{
	"codex":       {"auth.json", "history.jsonl", "sessions/2026/x.jsonl", "log/codex-tui.log", ".system/skill/SKILL.md", "installation_id"},
	"gemini-cli":  {"oauth_creds.json", "google_accounts.json", "tmp/h/checkpoints/x.json", "mcp-oauth-tokens.json", "installation_id"},
	"opencode":    {"auth.json", "mcp-auth.json", "kv.json", "node_modules/x/index.js"},
	"aider":       {".aider.chat.history.md", ".aider.input.history", ".aider.llm.history", ".aider.tags.cache.v4"},
	"szmelc-code": {"auth.json", "secrets.env", "auth-store.json", "sessions/2026/x.jsonl", "cache/t/c", "history.jsonl"},
}

func TestBuiltinNeverCapturesAuth(t *testing.T) {
	for name, secrets := range secretFiles {
		h, _ := Get(name)
		home := t.TempDir()
		write := func(rel string) {
			p := filepath.Join(home, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		var okFiles []string
		for _, p := range h.Paths {
			if strings.HasSuffix(p, "/") {
				write(p + "ok.md")
				okFiles = append(okFiles, p+"ok.md")
				// planted inside the listed dir
				for _, s := range append(secretFiles[name], "x/auth.json", "x/.env", "x/oauth_creds.json", "x/.credentials.json") {
					write(p + s)
				}
			} else {
				write(p)
				okFiles = append(okFiles, p)
			}
		}
		// top level of the harness root next to the allowed paths
		root := filepath.ToSlash(filepath.Dir(h.Paths[0]))
		prefix := root + "/"
		if root == "." {
			prefix = ""
		}
		for _, s := range secrets {
			write(prefix + s)
		}
		files, err := h.Files(home)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, f := range files {
			got[f.Rel] = true
			base := strings.ToLower(filepath.Base(f.Rel))
			for _, bad := range []string{"auth.json", "oauth_creds.json", "google_accounts.json", "history", ".env", "credentials", "token", "secret", "kv.json"} {
				if strings.Contains(base, bad) {
					t.Errorf("%s: captured sensitive %s", name, f.Rel)
				}
			}
			for _, seg := range []string{"sessions/", "log/", "tmp/", "node_modules/", ".system/"} {
				if strings.Contains(f.Rel, "/"+seg) {
					t.Errorf("%s: captured volatile %s", name, f.Rel)
				}
			}
		}
		for _, f := range okFiles {
			if !got[f] {
				t.Errorf("%s: expected %s in Files()", name, f)
			}
		}
	}
}

func TestBuiltinDetect(t *testing.T) {
	// dir/file presence and PATH, each isolated
	cases := []struct {
		name string
		mk   func(home, bin string) // create the evidence
	}{
		{"codex", func(h, _ string) { os.MkdirAll(filepath.Join(h, ".codex"), 0o755) }},
		{"gemini-cli", func(h, _ string) { os.MkdirAll(filepath.Join(h, ".gemini"), 0o755) }},
		{"opencode", func(h, _ string) { os.MkdirAll(filepath.Join(h, ".config", "opencode"), 0o755) }},
		{"aider", func(h, _ string) { os.WriteFile(filepath.Join(h, ".aider.conf.yml"), []byte("x"), 0o644) }},
		{"claude-code", func(h, _ string) { os.MkdirAll(filepath.Join(h, ".claude"), 0o755) }},
		{"szmelc-code", func(h, _ string) { os.MkdirAll(filepath.Join(h, ".szmelc", "profiles"), 0o755) }},
	}
	for _, c := range cases {
		h, _ := Get(c.name)
		home, bin := t.TempDir(), t.TempDir()
		t.Setenv("PATH", bin)
		if h.Detect(home) {
			t.Errorf("%s: detected on an empty HOME/PATH", c.name)
		}
		c.mk(home, bin)
		if !h.Detect(home) {
			t.Errorf("%s: config evidence not detected", c.name)
		}
		// binary only
		home2 := t.TempDir()
		if h.Detect(home2) {
			t.Errorf("%s: detected without evidence", c.name)
		}
		if err := os.WriteFile(filepath.Join(bin, h.Bin), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if !h.Detect(home2) {
			t.Errorf("%s: binary %q on PATH not detected", c.name, h.Bin)
		}
	}
}

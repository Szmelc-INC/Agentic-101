package harness

// Built-in harnesses besides claude-code. Config locations and install
// commands come from each tool's official documentation (links in Docs); see
// docs/agentic-harnesses.md. Paths are an allowlist of config files and
// directories: auth, sessions, history, logs and caches are never listed, and
// every harness also excludes them by name in case they appear inside a
// listed directory.

// authExclude names credential and token files of the tools below. The hard
// secret globs do not cover them (oauth_creds.json, auth.json, ...).
var authExclude = []string{"auth.json", "*oauth*", "*token*", "*secret*", "*.pem", "mcp-auth.json"}

// volatileExclude names per-run data that can sit inside a listed directory.
var volatileExclude = []string{"node_modules", ".git", "*.log", "*.sqlite*", "*.db", "*history*"}

func excl(groups ...[]string) []string {
	var out []string
	for _, g := range groups {
		out = append(out, g...)
	}
	return out
}

func init() {
	Register(Harness{
		Name:   "codex",
		Detect: DetectBy("codex", ".codex"),
		Bin:    "codex",
		Docs:   "https://github.com/openai/codex",
		Install: []InstallMethod{
			{ID: "npm", Command: "npm install -g @openai/codex", Needs: "npm"},
			{ID: "brew", Command: "brew install --cask codex", Needs: "brew"},
			{ID: "curl", Command: "curl -fsSL https://chatgpt.com/codex/install.sh | sh", Needs: "curl"},
		},
		Paths: []string{
			".codex/config.toml",
			".codex/AGENTS.md",
			".codex/AGENTS.override.md",
			".codex/prompts/",
			".codex/skills/",
			".codex/rules/",
		},
		Exclude: excl(authExclude, volatileExclude, []string{"sessions", "archived_sessions", "log", "logs", "tmp", ".system", "installation_id", "version.json"}),
	})
	Register(Harness{
		Name:   "gemini-cli",
		Detect: DetectBy("gemini", ".gemini"),
		Bin:    "gemini",
		Docs:   "https://github.com/google-gemini/gemini-cli",
		Install: []InstallMethod{
			{ID: "npm", Command: "npm install -g @google/gemini-cli", Needs: "npm"},
			{ID: "brew", Command: "brew install gemini-cli", Needs: "brew"},
		},
		Paths: []string{
			".gemini/settings.json",
			".gemini/GEMINI.md",
			".gemini/commands/",
			".gemini/extensions/",
			".gemini/skills/",
			".gemini/policies/",
		},
		Exclude: excl(authExclude, volatileExclude, []string{"google_accounts.json", "oauth_creds.json", "tmp", "installation_id", "trustedFolders.json"}),
	})
	Register(Harness{
		Name:   "opencode",
		Detect: DetectBy("opencode", ".config/opencode"),
		Bin:    "opencode",
		Docs:   "https://opencode.ai/docs",
		Install: []InstallMethod{
			{ID: "npm", Command: "npm install -g @opencode/cli", Needs: "npm"},
			{ID: "brew", Command: "brew install anomalyco/tap/opencode-v2", Needs: "brew"},
			{ID: "curl", Command: "curl -fsSL https://opencode.ai/v2/install | bash", Needs: "curl"},
		},
		Paths: []string{
			".config/opencode/opencode.json",
			".config/opencode/opencode.jsonc",
			".config/opencode/cli.json",
			".config/opencode/tui.json",
			".config/opencode/AGENTS.md",
			".config/opencode/agents/",
			".config/opencode/commands/",
			".config/opencode/agent/",
			".config/opencode/command/",
			".config/opencode/skills/",
			".config/opencode/plugins/",
			".config/opencode/plugin/",
			".config/opencode/themes/",
		},
		Exclude: excl(authExclude, volatileExclude, []string{"kv.json", "bun.lock*", "package-lock.json"}),
	})
	Register(Harness{
		Name:   "aider",
		Detect: DetectBy("aider", ".aider.conf.yml", ".aider.model.settings.yml", ".aider.model.metadata.json"),
		Bin:    "aider",
		Docs:   "https://aider.chat/docs/install.html",
		Install: []InstallMethod{
			{ID: "pip", Command: "python -m pip install aider-install && aider-install", Needs: "python"},
			{ID: "curl", Command: "curl -LsSf https://aider.chat/install.sh | sh", Needs: "curl"},
		},
		Paths: []string{
			".aider.conf.yml",
			".aider.model.settings.yml",
			".aider.model.metadata.json",
		},
		Exclude: excl(authExclude, []string{".aider*history*", ".aider.tags.cache*"}),
	})
	Register(Harness{
		Name:   "szmelc-code",
		Detect: DetectBy("szmelc-code", ".szmelc"),
		Bin:    "szmelc-code",
		Docs:   "https://github.com/Szmelc-INC/szmelc-code",
		Install: []InstallMethod{
			{ID: "git", Command: "git clone https://github.com/Szmelc-INC/szmelc-code", Needs: "git"},
			{ID: "deps", Command: "cd szmelc-code && npm install --ignore-scripts && npm run hydrate:model-data && bun install --cwd cc-engine", Needs: "bun"},
		},
		// A profile is a whole agent directory (settings, models, skills,
		// themes, sessions, credentials): only the config parts are
		// captured, the volatile and credential ones are excluded by name.
		Paths: []string{
			".szmelc/profiles/",
		},
		Exclude: excl(authExclude, volatileExclude, []string{"sessions", "cache", "secrets.env", "auth-store.json"}),
	})
}

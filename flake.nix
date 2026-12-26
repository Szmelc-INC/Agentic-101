{
  description = "Agentic-101: agentic (CLI/TUI), centrala (central session launcher), ctp (Claude teleprompter), claude-budget, statusbar-10k and a Claude Code mod";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      forAll = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
      version = "0.3.1";
      # One module, one vendor tree: both packages share the hash.
      # Recompute after changing go.mod/go.sum (no nix needed): see docs/claude-budget.md.
      vendorHash = "sha256-TvLQLKnRx0XiXXXxahkcRc08dufGKqZ7kZ3XxiuSttU=";
    in
    {
      packages = forAll (pkgs: rec {
        ctp = pkgs.buildGoModule {
          pname = "ctp";
          inherit version;
          src = ./.;
          inherit vendorHash;
          subPackages = [ "cmd/ctp" ];
          ldflags = [ "-s" "-w" "-X github.com/Szmelc-INC/Agentic-101/internal/cli.Version=${version}" ];
          nativeBuildInputs = [ pkgs.installShellFiles pkgs.makeWrapper ];
          postInstall = ''
            installShellCompletion --cmd ctp \
              --bash <($out/bin/ctp completion bash) \
              --zsh <($out/bin/ctp completion zsh) \
              --fish <($out/bin/ctp completion fish)
            install -Dm755 harnesses/claude-code/statusbar/statusbar.py $out/libexec/statusbar-10k
            makeWrapper ${pkgs.python3}/bin/python3 $out/bin/statusbar-10k --add-flags $out/libexec/statusbar-10k
            mkdir -p $out/share/agentic-101
            cp -r harnesses/claude-code/plugins $out/share/agentic-101/
            install -Dm644 LICENSE $out/share/licenses/ctp/LICENSE
            install -Dm644 README.md $out/share/doc/ctp/README.md
          '';
          postFixup = ''
            wrapProgram $out/bin/ctp --suffix PATH : ${pkgs.lib.makeBinPath [ pkgs.tmux ]}
          '';
          meta = {
            description = "Claude teleprompter: Claude Code's narration in a pinned strip above the session";
            homepage = "https://github.com/Szmelc-INC/Agentic-101";
            license = pkgs.lib.licenses.mit;
            mainProgram = "ctp";
          };
        };
        claude-budget = pkgs.buildGoModule {
          pname = "claude-budget";
          inherit version vendorHash;
          src = ./.;
          subPackages = [ "cmd/claude-budget" ];
          env.CGO_ENABLED = 0;
          ldflags = [ "-s" "-w" "-X github.com/Szmelc-INC/Agentic-101/internal/budget/cli.Version=${version}" ];
          nativeBuildInputs = [ pkgs.installShellFiles ];
          postInstall = ''
            installShellCompletion --cmd claude-budget \
              --bash <($out/bin/claude-budget completion bash) \
              --zsh <($out/bin/claude-budget completion zsh) \
              --fish <($out/bin/claude-budget completion fish)
            install -Dm644 harnesses/claude-code/budget-hook/budget_hook.py -t $out/lib/claude-budget
            install -Dm644 packaging/systemd/claude-budget-watch.timer -t $out/lib/systemd/user
            sed "s|%h/.local/bin/claude-budget|$out/bin/claude-budget|" packaging/systemd/claude-budget-watch.service \
              > claude-budget-watch.service
            install -Dm644 claude-budget-watch.service -t $out/lib/systemd/user
            install -Dm644 docs/claude-budget.md -t $out/share/doc/claude-budget
            install -Dm644 LICENSE $out/share/licenses/claude-budget/LICENSE
          '';
          meta = {
            description = "Claude Code 5h/7d usage budget: live probe, burn projection, alerts and an agent/effort planner";
            homepage = "https://github.com/Szmelc-INC/Agentic-101";
            license = pkgs.lib.licenses.mit;
            mainProgram = "claude-budget";
          };
        };
        agentic = pkgs.buildGoModule {
          pname = "agentic";
          inherit version vendorHash;
          src = ./.;
          subPackages = [ "cmd/agentic" ];
          env.CGO_ENABLED = 0;
          ldflags = [ "-s" "-w" "-X github.com/Szmelc-INC/Agentic-101/internal/agentic/cli.Version=${version}" ];
          nativeBuildInputs = [ pkgs.installShellFiles ];
          postInstall = ''
            installShellCompletion --cmd agentic \
              --bash <($out/bin/agentic completion bash) \
              --zsh <($out/bin/agentic completion zsh) \
              --fish <($out/bin/agentic completion fish)
            install -Dm644 docs/ROADMAP.md docs/agentic-*.md -t $out/share/doc/agentic
            install -Dm644 packaging/systemd/agentic-backup.timer -t $out/lib/systemd/user
            sed "s|/usr/bin/agentic|$out/bin/agentic|" packaging/systemd/agentic-backup.service \
              > agentic-backup.service
            install -Dm644 agentic-backup.service -t $out/lib/systemd/user
            install -Dm644 packaging/systemd/agentic-autopilot.timer -t $out/lib/systemd/user
            sed "s|/usr/bin/agentic|$out/bin/agentic|" packaging/systemd/agentic-autopilot.service \
              > agentic-autopilot.service
            install -Dm644 agentic-autopilot.service -t $out/lib/systemd/user
            install -Dm644 LICENSE $out/share/licenses/agentic/LICENSE
          '';
          meta = {
            description = "One CLI + TUI to find, run and manage agents, providers, sessions and their limits";
            homepage = "https://github.com/Szmelc-INC/Agentic-101";
            license = pkgs.lib.licenses.mit;
            mainProgram = "agentic";
          };
        };
        centrala = pkgs.buildGoModule {
          pname = "centrala";
          inherit version vendorHash;
          src = ./.;
          subPackages = [ "cmd/centrala" ];
          env.CGO_ENABLED = 0;
          ldflags = [ "-s" "-w" "-X github.com/Szmelc-INC/Agentic-101/internal/centrala/cli.Version=${version}" ];
          nativeBuildInputs = [ pkgs.installShellFiles ];
          postInstall = ''
            ln -s centrala $out/bin/hq
            installShellCompletion --cmd centrala \
              --bash <($out/bin/centrala completion bash) \
              --zsh <($out/bin/centrala completion zsh) \
              --fish <($out/bin/centrala completion fish)
            install -Dm644 docs/centrala.md -t $out/share/doc/centrala
            install -Dm644 LICENSE $out/share/licenses/centrala/LICENSE
          '';
          meta = {
            description = "Launch central Claude Code sessions: any mission, from anywhere, one workspace each";
            homepage = "https://github.com/Szmelc-INC/Agentic-101";
            license = pkgs.lib.licenses.mit;
            mainProgram = "centrala";
          };
        };
        default = ctp;
      });

      apps = forAll (pkgs: {
        default = {
          type = "app";
          program = "${self.packages.${pkgs.stdenv.hostPlatform.system}.ctp}/bin/ctp";
        };
        agentic = {
          type = "app";
          program = "${self.packages.${pkgs.stdenv.hostPlatform.system}.agentic}/bin/agentic";
        };
        centrala = {
          type = "app";
          program = "${self.packages.${pkgs.stdenv.hostPlatform.system}.centrala}/bin/centrala";
        };
        claude-budget = {
          type = "app";
          program = "${self.packages.${pkgs.stdenv.hostPlatform.system}.claude-budget}/bin/claude-budget";
        };
      });

      devShells = forAll (pkgs: {
        default = pkgs.mkShell {
          packages = [ pkgs.go pkgs.gopls pkgs.tmux pkgs.python3 pkgs.jq pkgs.gnumake ];
        };
      });
    };
}

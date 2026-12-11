{
  description = "weg development shell";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs, ... }:
    let
      forAllSystems = f: nixpkgs.lib.genAttrs [ "x86_64-linux" "aarch64-linux" "aarch64-darwin" ]
        (system: f nixpkgs.legacyPackages.${system});
      # nixos-unstable still ships go 1.27.4, which govulncheck flags
      # (GO-2026-7038, -7049, -7051, -7052). Build 1.27.5 from the official
      # source until nixpkgs catches up, then drop this and use go_1_27.
      goFor = pkgs: pkgs.go_1_27.overrideAttrs (old: rec {
        version = "1.27.5";
        src = pkgs.fetchurl {
          url = "https://go.dev/dl/go${version}.src.tar.gz";
          hash = "sha256-cri6xmlmaxpycG8HA7q/iTbzFhg6/UzcR5rbKlmzR3k=";
        };
      });
    in
    {
      # A Nix build leaves Version unstamped, so weg reports the version from
      # Go's build info; self update refuses a binary in the Nix store.
      packages = forAllSystems (pkgs: {
        default = (pkgs.buildGoModule.override { go = goFor pkgs; }) {
          pname = "weg";
          version = "2.0.0-dev";
          src = ./.;
          vendorHash = "sha256-TGK/FfLjY3kLZEoqokELUplKqUoaiGYFNxGkpeL3CQY=";
          subPackages = [ "." ];
          env.CGO_ENABLED = 0;
          ldflags = [
            "-s"
            "-w"
            "-X github.com/gavindsouza/weg/internal/build.Commit=${self.shortRev or self.dirtyShortRev or ""}"
          ];
          doCheck = false;
        };
      });

      devShells = forAllSystems (pkgs: rec {
        default = pkgs.mkShell {
          packages = [ (goFor pkgs) ] ++ (with pkgs; [
            golangci-lint
            go-arch-lint
            gotools
            govulncheck
            actionlint
            zizmor
            shellcheck
            lefthook
            yq-go
            process-compose
            jq
            ruff
            (python3.withPackages (ps: [ ps.pytest ps.mkdocs-material ]))
            gnumake
            git
            goreleaser
            syft
            file
            curl
          ]);
          # Use the pinned toolchain; never let go.mod trigger a toolchain download.
          GOTOOLCHAIN = "local";
        };
        # The default shell plus vhs, which brings ttyd, ffmpeg and a
        # browser, for make demos. Kept apart so check never pulls them.
        demos = pkgs.mkShell {
          inputsFrom = [ default ];
          packages = [ pkgs.vhs ];
          GOTOOLCHAIN = "local";
        };
      });
    };
}

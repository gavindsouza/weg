{
  description = "weg development shell";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { nixpkgs, ... }:
    let
      forAllSystems = f: nixpkgs.lib.genAttrs [ "x86_64-linux" "aarch64-linux" "aarch64-darwin" ]
        (system: f nixpkgs.legacyPackages.${system});
    in
    {
      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            go_1_27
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
            (python3.withPackages (ps: [ ps.pytest ]))
            gnumake
            git
          ];
          # Use the pinned toolchain; never let go.mod trigger a toolchain download.
          GOTOOLCHAIN = "local";
        };
      });
    };
}

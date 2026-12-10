{
  description = "gwn — workspace navigator TUI";

  nixConfig = {
    extra-substituters = [ "https://augtheo.cachix.org" ];
    extra-trusted-public-keys = [
      "augtheo.cachix.org-1:EQwWHlN4raFQXOo9xoJIuXxin8myWBtKHHAU+KB4Ouw="
    ];
  };

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs = { self, nixpkgs, flake-utils }:
    flake-utils.lib.eachDefaultSystem (system:
      let
        pkgs = nixpkgs.legacyPackages.${system};
        version = "0.1.0";
      in {
        packages.default = pkgs.buildGoModule {
          pname = "gwn";
          inherit version;
          src = ./.;
          vendorHash = null;
          nativeCheckInputs = [ pkgs.git ];
          ldflags = [ "-s" "-w" "-X github.com/augtheo/gwn/cmd.version=v${version}" ];
          meta = {
            description = "Git worktree/workspace navigator TUI";
            license = pkgs.lib.licenses.mit;
            mainProgram = "gwn";
          };
        };

        devShells.default = pkgs.mkShell {
          buildInputs = with pkgs; [
            go
            gopls
            golangci-lint
            gotools
            git
          ];
        };

        # buildGoModule already runs `go test` in its checkPhase.
        checks = {
          build = self.packages.${system}.default;
          vet = self.packages.${system}.default.overrideAttrs (_: {
            pname = "gwn-vet";
            buildPhase = "go vet ./...";
            doCheck = false;
            installPhase = "touch $out";
          });
        };

        apps.default = {
          type = "app";
          program = "${self.packages.${system}.default}/bin/gwn";
        };

        apps.release = {
          type = "app";
          program = pkgs.lib.getExe (pkgs.writeShellApplication {
            name = "gwn-release";
            runtimeInputs = with pkgs; [ git gnused gnugrep nix ];
            text = ''
              new="''${1:-}"
              if ! [[ "$new" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
                echo "usage: nix run .#release -- X.Y.Z" >&2
                exit 1
              fi
              tag="v$new"

              cd "$(git rev-parse --show-toplevel)"
              [[ "$(git branch --show-current)" == main ]] || { echo "not on main" >&2; exit 1; }
              [[ -z "$(git status --porcelain)" ]] || { echo "working tree is dirty" >&2; exit 1; }
              ! git rev-parse -q --verify "refs/tags/$tag" >/dev/null || { echo "tag $tag already exists" >&2; exit 1; }

              sed -i -E "s/^(\s*version = )\"[0-9.]+\";/\1\"$new\";/" flake.nix
              grep -q "version = \"$new\";" flake.nix || { echo "failed to update flake.nix" >&2; exit 1; }

              out="$(nix build --no-link --print-out-paths .#default)"
              got="$("$out/bin/gwn" --version)"
              if [[ "$got" != "gwn version $tag" ]]; then
                echo "built binary reports '$got', expected $tag" >&2
                git checkout -- flake.nix
                exit 1
              fi

              git commit -qm "Release $tag" flake.nix
              git tag -a "$tag" -m "Release $tag"
              echo "Tagged $tag. Push with:"
              echo "  git push origin main $tag"
            '';
          });
        };
      });
}

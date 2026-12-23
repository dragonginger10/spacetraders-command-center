{
  description = "SpaceTraders command center: a Go dashboard and automation server for spacetraders.io";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  };

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system} system);
    in
    {
      # nixosModules.default gets added in a later plan.

      packages = forAllSystems (pkgs: _: {
        default = pkgs.buildGoModule {
          pname = "stcc";
          version = nixpkgs.lib.fileContents ./internal/version/VERSION;
          src = ./.;
          subPackages = [ "cmd/stcc" ];
          vendorHash = "sha256-9BDbYR1cQsjAO9dd7iLoxkHsIsk8/ek7qzga4iamLq4=";
          env.CGO_ENABLED = 0;
          ldflags = [ "-s" "-w" ];
          # subPackages limits the default checkPhase to cmd/stcc, so run every test.
          checkPhase = ''
            runHook preCheck
            go test ./...
            runHook postCheck
          '';
          meta.mainProgram = "stcc";
        };
      });

      checks = forAllSystems (pkgs: system: {
        # Builds the package; its checkPhase runs `go test ./...`.
        default = self.packages.${system}.default;

        lint = pkgs.runCommand "stcc-lint"
          {
            nativeBuildInputs = [ pkgs.go pkgs.golangci-lint ];
          }
          ''
            export HOME=$TMPDIR
            export GOCACHE=$TMPDIR/go-cache
            export GOLANGCI_LINT_CACHE=$TMPDIR/golangci-cache
            export GOFLAGS=-mod=vendor
            export CGO_ENABLED=0
            cp -r ${./.} src
            chmod -R u+w src
            cd src
            rm -rf vendor
            cp -r ${self.packages.${system}.default.goModules} vendor
            golangci-lint run ./...
            touch $out
          '';
      });

      devShells = forAllSystems (pkgs: _: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            go
            gopls
            gotools
            golangci-lint
            delve
            sqlite
            sqlc
            just
          ];
          shellHook = ''
            export GOPATH="$PWD/.go"
            export PATH="$GOPATH/bin:$PATH"
          '';
        };
      });

      formatter = forAllSystems (pkgs: _: pkgs.nixfmt-rfc-style);
    };
}

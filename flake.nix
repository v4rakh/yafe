{
  description = "yafe flake";

  inputs = {
    nixpkgs.url = "github:nixos/nixpkgs/nixos-unstable";
    flake-parts.url = "github:hercules-ci/flake-parts";
  };

  outputs =
    inputs@{
      flake-parts,
      nixpkgs,
      self,
      ...
    }:
    flake-parts.lib.mkFlake { inherit inputs; } {
      systems = [
        "x86_64-linux"
        "aarch64-linux"
      ];

      perSystem =
        { pkgs, self', ... }:
        let
          version = "0.1.2";
          frontend = pkgs.stdenv.mkDerivation (finalAttrs: {
            pname = "yafe-ui";
            inherit version;
            src = ./internal/frontend/app;

            nativeBuildInputs = with pkgs; [
              nodejs_24
              pnpm_12
              pnpmConfigHook
            ];

            pnpmDeps = pkgs.fetchPnpmDeps {
              inherit (finalAttrs)
                pname
                version
                src
                ;
              fetcherVersion = 4;
              hash = "sha256-O+roVfHbumdiTYUaHxHJRfZzZuYSWYBHRuzOMaZqgTQ=";
            };

            buildPhase = ''
              pnpm build
            '';

            installPhase = ''
              runHook preInstall
              mkdir -p $out
              cp -r dist $out/
              runHook postInstall
            '';
          });
        in
        {
          packages.frontend = frontend;

          packages.server = pkgs.buildGoModule {
            pname = "yafe";
            inherit version;
            src = ./.;
            go = pkgs.go_1_26;
            tags = [ "embed" ];
            doCheck = false;
            ldflags = [
              "-s"
              "-w"
            ];
            vendorHash = "sha256-ddSWhqEYCjHH0iKJjgKnTffLFCTLseuWc+2cN9yy0Jo=";

            preBuild = ''
              mkdir -p internal/frontend/app
              cp -r ${frontend}/dist internal/frontend/app
            '';
            buildInputs = [ frontend ];
          };

          packages.default = self'.packages.server;

          devShells.default = pkgs.mkShell {
            packages = with pkgs; [
              git-cliff
              gnumake
              go_1_26
              golangci-lint
              govulncheck
              grype
              nodejs_24
              pnpm_12
            ];
          };
        };

      flake = {
        nixosModules.default = import ./nix/module.nix {
          inherit self;
          lib = nixpkgs.lib;
        };
      };
    };
}

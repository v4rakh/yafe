{
  description = "yafe flake";

  inputs = {
    nixpkgs.url = "github:nixos/nixpkgs/nixos-unstable-small";
    flake-parts.url = "github:hercules-ci/flake-parts";
    versync = {
      url = "git+https://git.myservermanager.com/varakh/versync?ref=refs/tags/v0.2.0";
      inputs.nixpkgs.follows = "nixpkgs";
    };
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
        {
          pkgs,
          self',
          inputs',
          ...
        }:
        let
          version = "0.3.1";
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
              hash = "sha256-pkaZ8vBf+LVY+2siTpdFe4aX0II/+sqaphpKlL+kFRI=";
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
            env.CGO_ENABLED = "0";
            ldflags = [
              "-s"
              "-w"
            ];
            vendorHash = "sha256-GKV6m9uP4a3OLNvgi7ig8oxAqoutvUi+ItCmoS5+1PA=";

            preBuild = ''
              mkdir -p internal/frontend/app
              cp -r ${frontend}/dist internal/frontend/app
            '';
            buildInputs = [ frontend ];
          };

          packages.default = self'.packages.server;

          # 'nix build .#checks.x86_64-linux.nixos-module' boots a VM, so it needs KVM.
          checks.nixos-module = import ./nix/test.nix { inherit pkgs self; };

          packages.oci = pkgs.dockerTools.buildLayeredImage {
            name = "yafe";
            tag = "build";
            contents = [
              pkgs.bash
              pkgs.cacert
              pkgs.coreutils
              pkgs.diffutils
              pkgs.findutils
              pkgs.gawk
              pkgs.gnugrep
              pkgs.gnused
              pkgs.gnutar
              pkgs.gzip
              pkgs.jq
              pkgs.dockerTools.usrBinEnv
            ];
            enableFakechroot = true;
            fakeRootCommands = ''
              mkdir -p /data
              chgrp -R 0 /data
              chmod -R g=u /data
              mkdir -p /tmp
              chmod 1777 /tmp
            '';
            config = {
              Entrypoint = [ "${self'.packages.server}/bin/yafe" ];
              Cmd = [ "serve" ];
              User = "65532:0";
              WorkingDir = "/data";
              Env = [
                "YAFE_SOCKET_ENABLED=false"
                "YAFE_HTTP_ENABLED=true"
                "YAFE_HTTP_LISTEN=:8080"
                "YAFE_METRICS_LISTEN=:9090"
                "YAFE_QUEUE_DIR=/data/queue"
                "YAFE_FLOWS_DIR=/data/flows"
                "YAFE_SCHEDULES_DIR=/data/schedules"
                "YAFE_AUTH_KEYS_FILE=/data/keys.json"
                "YAFE_SECRETS_FILE=/data/secrets.json"
                "YAFE_TOOL_CACHE_DIR=/data/tools"
                "SSL_CERT_FILE=${pkgs.cacert}/etc/ssl/certs/ca-bundle.crt"
              ];
              ExposedPorts = {
                "8080/tcp" = { };
                "9090/tcp" = { };
              };
              Labels = {
                "org.opencontainers.image.title" = "YaFE";
                "org.opencontainers.image.description" = "Yet another Flow Engine";
                "org.opencontainers.image.source" = "https://git.myservermanager.com/varakh/yafe";
              };
            };
          };

          devShells.default = pkgs.mkShell {
            packages = with pkgs; [
              curl
              git-cliff
              gnumake
              go_1_26
              golangci-lint
              govulncheck
              grype
              jq
              kubernetes-helm
              nodejs_24
              openssh
              pnpm_12
              inputs'.versync.packages.default
            ];
            # @playwright/test in package.json must have the same version as playwright-driver
            PLAYWRIGHT_BROWSERS_PATH = pkgs.playwright-driver.browsers-chromium;
            PLAYWRIGHT_SKIP_VALIDATE_HOST_REQUIREMENTS = "true";
          };
        };

      flake = {
        nixosModules.default = import ./nix/module.nix {
          inherit self;
          lib = nixpkgs.lib;
        };

        # The ready-made flows of _doc/contrib/flows, by name, for services.yafe.flows.
        flows = nixpkgs.lib.mapAttrs (name: _: ./_doc/contrib/flows + "/${name}/flow.yaml") (
          nixpkgs.lib.filterAttrs (_: type: type == "directory") (builtins.readDir ./_doc/contrib/flows)
        );
      };
    };
}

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
          version = "0.2.1";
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
              hash = "sha256-POSvH8y6igpQcIzQB1MqsJCOLn7uGASqLzzlXpQHufM=";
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
            vendorHash = "sha256-pmowdBsX3sAz2oGN6cS5oWLne9cyt4sF3aP60YFvzX0=";

            preBuild = ''
              mkdir -p internal/frontend/app
              cp -r ${frontend}/dist internal/frontend/app
            '';
            buildInputs = [ frontend ];
          };

          packages.default = self'.packages.server;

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
      };
    };
}

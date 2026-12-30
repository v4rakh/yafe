{ self, lib }:
{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.services.yafe;
  esc = lib.escapeShellArg;
  stateDir = "/var/lib/yafe";
  flowsDir = cfg.environment.YAFE_FLOWS_DIR or "${stateDir}/flows";
  schedulesDir = cfg.environment.YAFE_SCHEDULES_DIR or "${stateDir}/schedules";

  scheduleJSON =
    name: s:
    pkgs.writeText "yafe-schedule-${name}.json" (
      builtins.toJSON {
        inherit name;
        inherit (s) flow inputs;
        type = if s.cron != null then "cron" else "interval";
        expression = if s.cron != null then s.cron else s.interval;
      }
    );

  # Runs before yafe starts, which loads the files. A schedule keeps its creation time, its last run and whether it
  # is enabled, so a restart neither re-enables a schedule disabled in the UI nor shifts an interval.
  installDeclared = pkgs.writeShellScript "yafe-install-declared" ''
    set -euo pipefail
    mkdir -p ${esc flowsDir} ${esc schedulesDir}
    ${lib.concatStrings (
      lib.mapAttrsToList (name: file: ''
        install -m 0640 ${esc file} ${esc "${flowsDir}/${name}.yaml"}
      '') cfg.flows
    )}
    now=$(date -u +%FT%TZ)
    ${lib.concatStrings (
      lib.mapAttrsToList (name: s: ''
        f=${esc "${schedulesDir}/${name}.json"}
        old=()
        [ -f "$f" ] && old=("$f")
        ${lib.getExe pkgs.jq} -s --arg now "$now" '{created_at: $now, enabled: true} + add' "''${old[@]}" ${scheduleJSON name s} > "$f.tmp"
        mv "$f.tmp" "$f"
      '') cfg.schedules
    )}
  '';
in
{
  options.services.yafe = {
    enable = lib.mkEnableOption "[yafe](https://git.myservermanager.com/varakh/yafe) - enable yafe daemon";

    package = lib.mkOption {
      type = lib.types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
      defaultText = lib.literalExpression "self.packages.\${system}.default";
      description = "The yafe package to use.";
    };

    extraPackages = lib.mkOption {
      type = lib.types.listOf lib.types.package;
      default = [ pkgs.bash ];
      defaultText = lib.literalExpression "[ pkgs.bash ]";
      example = lib.literalExpression "[ pkgs.bash ]";
      description = "Extra packages to add to PATH for the yaefe daemon process.";
    };

    environment = lib.mkOption {
      type = lib.types.attrsOf lib.types.str;
      default = { };
      example = {
        YAFE_HTTP_LISTEN = "127.0.0.1:8080";
      };
      description = ''
        Environment variables for yafe. Non-sensitive values go here.
        Secrets (YAFE_AUTH_KEY, YAFE_SECRETS_KEY, etc.) must be
        set via {option}`environmentFiles` so they are not stored in the nix store.
        Steps of flows only get the variables named in YAFE_STEP_ENV. To pass others to steps,
        add their names there, or declare them as secrets with `from: env`.
        See [configuration reference](https://git.myservermanager.com/varakh/yafe) for all options.
      '';
    };

    environmentFiles = lib.mkOption {
      type = lib.types.listOf lib.types.path;
      default = [ ];
      example = [ "/run/secrets/yafe.env" ];
      description = ''
        Files containing additional environment variables for yafe.
        Secrets such as YAFE_AUTH_KEY and YAFE_SECRETS_KEY must be provided here
        rather than in {option}`environment` to avoid storing them in the nix store.
        Steps of flows do not see these variables unless named in YAFE_STEP_ENV.
      '';
    };

    flows = lib.mkOption {
      type = lib.types.attrsOf lib.types.path;
      default = { };
      example = lib.literalExpression "inputs.yafe.flows";
      description = ''
        Flows to install, by name, written to the flows directory on every start. The flake's `flows` output holds
        the ready-made flows of `_doc/contrib/flows`: `inputs.yafe.flows` installs all of them.
      '';
    };

    schedules = lib.mkOption {
      type = lib.types.attrsOf (
        lib.types.submodule {
          options = {
            flow = lib.mkOption {
              type = lib.types.str;
              description = "Flow the schedule triggers.";
            };
            cron = lib.mkOption {
              type = lib.types.nullOr lib.types.str;
              default = null;
              example = "0 6 * * *";
              description = "Cron expression, 5 fields or 6 with seconds first.";
            };
            interval = lib.mkOption {
              type = lib.types.nullOr lib.types.str;
              default = null;
              example = "1h";
              description = "Interval between runs.";
            };
            inputs = lib.mkOption {
              type = lib.types.attrsOf lib.types.str;
              default = { };
              description = "Inputs of the jobs the schedule starts.";
            };
          };
        }
      );
      default = { };
      description = "Schedules to install, by name, written to the schedules directory on every start.";
    };
  };

  config = lib.mkIf cfg.enable {
    assertions = lib.mapAttrsToList (name: s: {
      assertion = (s.cron == null) != (s.interval == null);
      message = "services.yafe.schedules.${name} needs exactly one of cron and interval.";
    }) cfg.schedules;

    # A fixed user, not DynamicUser: tools such as ssh take the home from the user database.
    users.users.yafe = {
      isSystemUser = true;
      group = "yafe";
      home = stateDir;
    };
    users.groups.yafe = { };

    systemd.services.yafe = {
      description = "yafe - a lightweight workflow engine";
      wantedBy = [ "multi-user.target" ];
      after = [ "network.target" ];
      path = cfg.extraPackages;

      environment = {
        XDG_STATE_HOME = "/var/lib";
        XDG_RUNTIME_DIR = "/run";
      }
      // cfg.environment;

      serviceConfig = {
        ExecStartPre = lib.mkIf (cfg.flows != { } || cfg.schedules != { }) installDeclared;
        ExecStart = "${cfg.package}/bin/yafe serve";
        EnvironmentFile = cfg.environmentFiles;
        User = "yafe";
        Group = "yafe";
        StateDirectory = "yafe";
        StateDirectoryMode = "0750";
        RuntimeDirectory = "yafe";
        ProtectSystem = "strict";
        # Jobs keep their state below /tmp, which ProtectSystem leaves read-only.
        PrivateTmp = true;
        ProtectHome = true;
        RestrictNamespaces = true;
        PrivateDevices = true;
        ProtectKernelTunables = true;
        ProtectKernelModules = true;
        ProtectControlGroups = true;
        LockPersonality = true;
        MemoryDenyWriteExecute = true;
        RestrictRealtime = true;
      };
    };
  };
}

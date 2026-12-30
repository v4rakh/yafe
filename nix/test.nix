{ pkgs, self }:
pkgs.testers.runNixOSTest {
  name = "yafe-module";

  nodes.machine =
    { pkgs, ... }:
    {
      imports = [ self.nixosModules.default ];
      environment.systemPackages = [
        self.packages.${pkgs.stdenv.hostPlatform.system}.default
        pkgs.jq
      ];

      services.yafe = {
        enable = true;
        extraPackages = [
          pkgs.bash
          pkgs.coreutils
        ];
        environment.YAFE_SOCKET_ENABLED = "true";
        flows.hello = pkgs.writeText "hello.yaml" ''
          runs-on: host
          secrets:
            - name: token
              from:
                file: ${pkgs.writeText "token" "s3cret\n"}
          steps:
            - name: write
              kind: shell
              cmd: printf '%s %s' "''${{ secrets.token }}" "$YAFE_INPUT_WHO" > "$HOME/out"
        '';
        schedules.hello = {
          flow = "hello";
          interval = "1h";
          inputs.who = "world";
        };
      };
    };

  testScript = ''
    cli = "YAFE_SOCKET=/run/yafe/yafe.sock yafe"
    schedule = "/var/lib/yafe/schedules/hello.json"

    machine.wait_for_unit("yafe.service")
    machine.wait_until_succeeds(f"{cli} flows list | grep -q hello", timeout=30)
    machine.succeed(f"{cli} schedules get hello | grep -q world")

    machine.succeed(f"{cli} jobs enqueue -i who=world hello")
    machine.wait_until_succeeds("test \"$(cat /var/lib/yafe/out)\" = 's3cret world'", timeout=30)

    # A restart installs the files again but keeps a schedule disabled in the UI and its creation time.
    machine.succeed(f"{cli} schedules disable hello")
    created = machine.succeed(f"jq -r .created_at {schedule}")
    machine.systemctl("restart yafe.service")
    machine.wait_for_unit("yafe.service")
    machine.succeed(f"jq -e '.enabled == false and .flow == \"hello\"' {schedule}")
    assert machine.succeed(f"jq -r .created_at {schedule}") == created
  '';
}

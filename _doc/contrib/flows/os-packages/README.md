# README

Reports the pending package updates of the host yafe runs on to upda, one update per package: the package as
application, the available version as version, and the package manager and installed version as metadata. It uses the
first of `apt`, `dnf` and `apk` it finds.

A package which is upgraded is no longer reported, but upda keeps its update until it is deleted there.

See [the overview](../README.md) for the setup and the inputs all flows share. The flow has no inputs of its own.

## Requirements

- Debian, Ubuntu or another distribution with `apt`, Fedora, RHEL or another one with `dnf`, or Alpine with `apk`.
  NixOS and other distributions are not supported.
- No root. The flow only reads what the package manager knows, so its index has to be refreshed by root:
  - `apt`: Debian and Ubuntu refresh it daily with `apt-daily.timer`, which is enabled by default.
  - `dnf`: `dnf check-update` refreshes it in a cache of yafe's user.
  - `apk`: Alpine doesn't refresh it on its own. Run `apk update` as root, e.g. daily from cron.
- Network access for `dnf`, which downloads the repository metadata itself.
- With the [step sandbox](../../../Configuration.md#step-sandbox), the paths below `/var` which the package manager reads,
  e.g. `/var/lib/apt`, `/var/lib/dpkg` and `/var/cache/apt` for `apt`, added to `YAFE_STEP_SANDBOX_PATHS`, and for
  `dnf` its cache directory to `YAFE_STEP_SANDBOX_RW_PATHS`.

An hourly schedule is enough.

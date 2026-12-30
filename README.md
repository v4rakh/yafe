# README

YaFE (**Y**et **a**nother **F**low **E**ngine) - a lightweight **Go-based workflow engine** that executes steps defined
in simple YAML files. Ideal for small CI/CD, deployment scripts, and other automation tasks.

The main git repository is hosted at
[https://git.myservermanager.com/varakh/yafe](https://git.myservermanager.com/varakh/yafe). Other repositories are
mirrors and pull requests, issues, and planning are managed there.

Contributions are very welcome, please see [Development and contribution](#development-and-contribution).

## [Official documentation](./_doc/Home.md)

Please head over to the documentation for setup, usage, and operation. This section mainly focuses on development.

## Development and contribution

The most straightforward way to get started is by looking into available commands inside the `Makefile`.

For the full setup, you need the following tools:

- go (see minimum version in `go.mod`)
- make to execute commands of the `Makefile`
- Node and pnpm for the front-end

Quick start is to open two terminals and run each of the commands in one of them:

```shell
make dev-server
make dev-web
```

### Git workflow

The main branch is `main`. It's protected and only eligible users can push to it. Merge requests to protected branches
are safeguarded: they need review or at least a successful pipeline run to be merged.

- Use conventional commits as commit style and branch naming strategy, e.g., `feat/`, `fix/`, `refactor/`, `chore/`, or
  `ci/`
- **All** merge request commits should have a meaningful commit **title** and **message** stating the **why**
- Use atomic git commits, separate **preparatory** from **functional** commits to speed up review
- Avoid merging trunk back, use `git-rebase`

### Pipeline workflow

Pipeline runs

- on merge request change (open, new push, ...)
- on protected branches

This means you need to create a merge request to trigger a pipeline run. Without merge request, no build is triggered,
thus your code cannot be merged.

### Dependency updates

Dependency updates are handled by Renovate using the `renovate.json5` file. The base branch is `main`.

Major updates undergo manual review.

### Releases

The version in the files `.versync.yaml` lists is always the version of the next release. On every push, the
[version guard](https://git.myservermanager.com/msm/forgejo-actions-version-guard) requires it to be the next patch
after the last tag, unless the commits since then call for more: a `feat` needs the next minor version, a breaking
change the next major version, or the next minor version while the major version is 0. An MR that adds the first `feat`
or breaking change since the last release raises the version itself with `versync bump minor` or `versync bump major`
in `nix develop`.

The `release.yaml` workflow releases `main` through
[auto-release](https://git.myservermanager.com/msm/forgejo-actions-auto-release):

- on the 1st of every month at 04:00 UTC, if the pipeline passed on the latest commit of `main`, never a major version
- when run by hand on `main`, majors included. It does not check the pipeline, so start it only on a green `main`

It releases only if there are commits since the last tag that would appear in the changelog. It tags the current commit
with the version from the files, raises them to the next patch in a `release: prepare next cycle` commit and pushes
both. The same run then publishes the tag: the binaries, the OCI image, the chart and a Forgejo release with the
changelog from `git-cliff`. Pushing a tag publishes nothing. The tag in the Nix example of
[Deployment](./_doc/Deployment.md#nix) is updated by hand.

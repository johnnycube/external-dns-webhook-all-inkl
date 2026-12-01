# Contributing

Issues and pull requests are welcome. For a substantial change, open an issue
first.

## Setup

Go (the version in `go.mod`) and [gitleaks](https://github.com/gitleaks/gitleaks).
`make tools` installs the pinned Go tools (golangci-lint, govulncheck,
gocover-cobertura, go-licenses). [prek](https://github.com/j178/prek) runs the
git hooks: `prek install`.

## Checks

`make check` is the definition of green: lint (Go and workflows), tests with
the race detector, coverage of at least 80 %, vulnerability, license and secret
scans, the build and `fleetlint check`. CI runs the same target. `make help`
lists all targets.

## Releases

On a clean, up-to-date `main`:

1. Turn `## [Unreleased]` in `CHANGELOG.md` into `## [<version>] - <date>`
   and set the image tag in `deploy/external-dns-values.yaml`.
2. Run `make test-live` against a KAS zone (README.md, "Live test").
3. `make release V=<version> LIVE=passed` runs `make check` and signs the
   tag; `git push origin v<version>` publishes the image, and `release.yaml`
   creates the GitHub Release from the CHANGELOG section once it is
   published.

A release `vX.Y.Z` publishes the image as `vX.Y.Z`, `vX.Y`, `vX` and
`latest`; a build from `main` gets only `sha-<short>`.

## Pull requests

- Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/)
  (`feat:`, `fix:`, `chore(deps):` …); the commit-msg hook checks them.
- New behaviour comes with a test against the in-memory KAS fake in
  `internal/kasprovider` — tests never call the real KAS API, except the
  opt-in live test behind the `live` build tag.

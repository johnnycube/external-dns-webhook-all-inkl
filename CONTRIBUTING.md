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

## Pull requests

- Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/)
  (`feat:`, `fix:`, `chore(deps):` …); the commit-msg hook checks them.
- New behaviour comes with a test against the in-memory KAS fake in
  `internal/kasprovider` — tests never call the real KAS API.

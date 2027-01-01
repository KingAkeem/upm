# UPM

UPM provides a small, common command-line interface for inspecting, fetching, and publishing packages across npm and PyPI, and for publishing GitHub Releases.

## Supported registries

- npm
- PyPI
- GitHub Releases (publish only)

## Install

With Go 1.20 or newer:

```bash
go install github.com/KingAkeem/upm/cmd/upm@latest
```

Or run it without installing, which is convenient in CI. Replace `latest` with a tag or commit to pin a version:

```bash
go run github.com/KingAkeem/upm/cmd/upm@latest publish -n example-package -r pypi
```

To build from a clone:

```bash
git clone git@github.com:KingAkeem/upm.git
cd upm
go build -o upm ./cmd/upm
```

## Inspect package trust metadata

`inspect` reports registry-provided fields separately from UPM's inferred warnings. A warning is a review prompt, not verified evidence that a package is unsafe.

```bash
./upm inspect -n requests -r pypi
./upm inspect -n vue -r npm
./upm inspect -n example-package -r all
```

Verified metadata includes the latest version, license, maintainers or authors, release and update times, deprecated or yanked status when the registry exposes it, and package and repository URLs.

Inferred warnings cover:

- missing license, maintainer, repository, or update metadata
- packages whose last reported update is more than two years old
- registry-reported deprecation or yanking

Always review the verified fields and linked upstream sources before making a dependency decision.

## Fetch package metadata

```bash
./upm fetch -n vue -r npm
./upm fetch -n requests -r pypi
```

Omit `-r` to query both supported registries.

## Verbose output

Use `-v` or `--verbose` after the action to see registry setup and progress on
stderr, for example `./upm fetch -v -n vue`. This also works with `inspect` and
`publish`. It does not change stdout or enable publishing.

## Publish safely

Publishing is a dry run by default. The preview identifies the registry, account label, package, and credential source without executing a build or upload command.

```bash
./upm publish -n example-package -r npm
./upm publish -n example-package -r pypi --dry-run
```

To build and validate a package without uploading it, use `--check`. Unlike a dry run, it runs commands: for PyPI the same build, name check and `twine check` as a real publish, and for npm `npm publish --dry-run`, which also runs the package's publish lifecycle scripts. It works on one registry at a time and needs no credentials for PyPI.

```bash
./upm publish -n example-package -r pypi --check
```

After reviewing the plan, add `--execute` to publish to exactly one registry:

```bash
./upm publish -n example-package -r npm --execute
./upm publish -n example-package -r pypi --execute
```

Run `--check` and `--execute` from the package directory. npm requires the exact `name` from `package.json`, including the scope. For PyPI, UPM builds with `python -m build`, so projects using `pyproject.toml` (hatchling, setuptools, and other backends) or `setup.py` work. It builds into a fresh temporary directory and checks the `Name` in each wheel or source distribution (`.tar.gz` or `.zip`) before invoking Twine. It then runs `twine check` on those files and uploads only if the check passes. PyPI names are case-insensitive and runs of `-`, `_` and `.` are equivalent. If any name is missing or mismatched, nothing is uploaded. The wheel is built from the sdist, so leftovers in `build/` do not end up in it. Existing files in `build/` and `dist/` are neither uploaded nor removed. Interrupting the command (Ctrl-C) removes the temporary directory and exits with an error.

PyPI publishing needs Twine on `PATH` and the `build` package (`python3 -m pip install build`). UPM runs `python3` unless `UPM_PYTHON` names another interpreter. The build installs the project's build requirements into an isolated environment, which needs access to a package index.

npm and Twine inherit standard input so they can prompt for authentication. A dry run needs no local package files.

### GitHub Releases

`-r github` releases files you have already built. It does not build them or create tags. `-n` is the repository as `owner/name`.

```bash
git tag v1.2.0 && git push origin v1.2.0
./upm publish -r github -n owner/name --tag v1.2.0 --asset 'dist/*' --check
./upm publish -r github -n owner/name --tag v1.2.0 --asset 'dist/*' --execute
```

Run `--check` and `--execute` inside the repository. Both require that:

- `origin` is the named github.com repository
- tracked files have no uncommitted changes (untracked build output is fine)
- the tag has been pushed and points at the current commit
- no release, including a draft, already uses the tag
- every `--asset` file or glob matches non-empty files with distinct names, using only letters, digits, `.`, `_`, `+` and `-`

Repeat `--asset` for several files, and quote globs so that UPM expands them (`**` is not supported). UPM uploads a `SHA256SUMS` file with the assets. If you include your own `SHA256SUMS` or `SHA256SUMS.txt`, it is verified against the other assets instead.

Publishing creates a draft, uploads the files, then makes the release public. If a step fails, look for a leftover draft and delete it before retrying. Use `--no-assets` for a release without files, `--notes-file` to replace the generated notes, and `--prerelease` to mark a prerelease. `github` is not included in `-r all`.

If your repository already releases from GitHub Actions, pushing the tag may start that workflow, so use one or the other.

It needs `git` and the [GitHub CLI](https://cli.github.com/), signed in with `gh auth login` or `GH_TOKEN`.

### Credentials

UPM does not accept password command-line flags and does not print credential values.

For npm, authenticate with `npm login` or configure an npm access token through npm's supported configuration or environment mechanism. For PyPI, configure Twine using an environment or CI secret, `.pypirc`, or a system keyring. Token-based PyPI authentication should use `__token__` as `TWINE_USERNAME`; provide `TWINE_PASSWORD` through a protected environment rather than shell history.

Use `--account` only to label the non-secret identity shown in a preview. It is not used as a credential.

## Development

The GitHub Actions pipeline runs the same checks on pushes and pull requests:

```bash
go test ./...
go vet ./...
go build -o /tmp/upm ./cmd/upm
/tmp/upm publish -n example-package -r npm
```

The last command is a local dry-run publish preview. It does not contact npm or
publish anything.

## CI/CD

`.github/workflows/ci.yml` runs on pull requests, pushes to `main` or `master`,
and manual dispatch. It installs the Go version declared in `go.mod`, runs
tests, runs `go vet`, builds the CLI, performs a dry-run publish smoke test, and
uploads the Linux CLI binary as a workflow artifact.

## Contributing

Contributions are welcome. Create a focused branch, add tests for behavioral changes, and open a pull request against this repository.

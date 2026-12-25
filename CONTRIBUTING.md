# Contributing to roots

Changes land through pull requests. `main` is protected and `CI Complete` gates the merge.

## Check the PR title and body first

CI fails a PR whose title or body breaks the PR Hygiene rules, and that only
shows after `gh pr create`. Write the body to a file from the PR template and
run the check locally before opening the PR:

```sh
gh api -H 'Accept: application/vnd.github.raw' \
  repos/MustardSeedNetworks/.github/contents/scripts/check-pr-body.py |
  python3 - --title 'fix(api): handle empty body' --body-file body.md
```

It runs `scripts/check-pr-body.py` from `MustardSeedNetworks/.github`, which
reads the rules out of this repo's own `.github/workflows/pr-hygiene.yml`
instead of keeping a copy, so it cannot disagree with CI. It needs `gh` signed
in. Exit 0 means the title and body pass; the failures it prints are the ones
CI would print.

## Local hooks

`.pre-commit-config.yaml` holds the local checks. Commit runs the fast ones (hygiene, gofmt, Biome on staged
`ui/` files, gitleaks, actionlint and zizmor on changed workflows). Push runs `go vet`, golangci-lint on new
code, `tsc` and the Vitest tests related to the pushed `ui/` files. No full suite runs locally; CI does that.

```sh
brew install pre-commit   # or: pipx install pre-commit
pre-commit install        # installs the pre-commit and pre-push hooks
```

`pre-commit install` refuses to run when a global `core.hooksPath` is set. In that case the global hook
must call `pre-commit hook-impl` for this config itself.

The Go tests need umask 022. With 002, the default for `su` and on some Linux systems, the folders they make can be
written by the group, and `pkg/securedir` refuses those.

## Releases

release-please opens the release PR and arms it at most once a day: only
when the latest release is at least 20 hours old. Until then the PR keeps
accumulating merged changes.

To ship a security fix sooner, merge the release PR by hand once its checks
are green:

```bash
pr=$(gh pr list --head release-please--branches--main \
  --json number --jq '.[0].number')
gh pr merge --squash --auto "$pr"
```

To hold a release, label the release PR `release: hold`; the daily arm step
then leaves it alone.

After a release that changed `pkg/credstore` or `pkg/passkey`, move the test of
its format on to that release:

```bash
cd pkg/credstore/testdata/previous
go get github.com/MustardSeedNetworks/roots@vX.Y.Z && go mod tidy
dir=$(mktemp -d) && go run . write "$dir"
mv "$dir/credential.key" key.json && mv "$dir/credentials.sealed" store.sealed
```

---
name: create-release
description: Create a new vX.Y.Z release by tagging main, which starts the Release workflow and publishes a GitHub release with the binaries. Use when asked to make or cut a release (not a prerelease).
---

# Create release

A release is a tag `vX.Y.Z`. Pushing it runs `.github/workflows/release.yml`, which tests the code, builds
binaries for Linux, Windows and macOS, smoke-tests each one, and publishes a GitHub release. The workflow
creates the release, so do not create it by hand.

Pushing a tag publishes a public release. Run this only when the user has asked for a release.

## 1. Check the starting point

```sh
git fetch --tags origin
git switch main            # refuse to continue on any other branch
git pull --ff-only origin main
git status --short         # must print nothing
make check                 # gofmt, go vet, tests with -race, markdownlint
```

Stop and report if any of these fail.

## 2. Choose the version

Use the version the user gave (`vX.Y.Z`). If they gave none, bump the patch number of the latest `v*` tag,
or start at `v0.1.0` when there is none:

```sh
last="$(git tag -l 'v[0-9]*.[0-9]*.[0-9]*' | sort -V | tail -n 1)"
echo "latest: ${last:-none}"
```

Check the version is well formed (`^v[0-9]+\.[0-9]+\.[0-9]+$`) and that the tag does not exist yet:
`git rev-parse -q --verify "refs/tags/$version"` must print nothing. A version the user named that does not
exist yet is fine; do not bump it again.

A release should not repeat a prerelease's code by accident, so list what changed since the last release:

```sh
git log --oneline "${last:-$(git rev-list --max-parents=0 HEAD | tail -n 1)}"..HEAD
```

If there is nothing new since the last release, stop and tell the user.

## 3. Tag and push

Tag the commit checked in step 1, and say which commit it is:

```sh
git tag -a "$version" -m "Release $version" HEAD
git push origin "$version"
```

## 4. Watch the run and report

```sh
run_id="$(gh run list --workflow release.yml --limit 1 --json databaseId --jq '.[0].databaseId')"
gh run watch "$run_id" --exit-status
```

If the run succeeds, print the release URL and confirm it is not a prerelease:

```sh
gh release view "$version" --json url,isPrerelease --jq '"\(.url) prerelease=\(.isPrerelease)"'
```

If the run fails, show only the failing step's log:

```sh
gh run view "$run_id" --log-failed | tail -n 60
```

Report the failure and stop. Do not delete or move the tag, and do not retry, unless the user asks.

## Report

Give the version, the commit it points to, the run result, and the release URL. Say plainly if the run failed.

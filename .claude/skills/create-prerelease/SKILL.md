---
name: create-prerelease
description: Create the next pre-release-NNN tag on main, which starts the Release workflow and publishes a GitHub prerelease with the binaries. Use when asked to make or cut a prerelease.
---

# Create prerelease

A prerelease is a tag `pre-release-NNN` (three digits, counting up from 001). Pushing it runs
`.github/workflows/release.yml`, which tests the code, builds binaries for Linux, Windows and macOS,
smoke-tests each one, and publishes a GitHub release marked as a prerelease. Nothing else creates the
release, so do not create it by hand.

Pushing a tag publishes a public release. Run this only when the user has asked for a prerelease.

## 1. Check the starting point

```sh
git fetch --tags origin
git switch main            # refuse to continue on any other branch
git pull --ff-only origin main
git status --short         # must print nothing
make check                 # gofmt, go vet, tests with -race, markdownlint
```

Stop and report if any of these fail. Do not tag a commit that fails `make check`.

## 2. Pick the next number

```sh
last="$(git tag -l 'pre-release-*' | sed 's/^pre-release-//' | sort -n | tail -n 1)"
next="$(printf 'pre-release-%03d' $(( 10#${last:-0} + 1 )))"
echo "$next"
```

The tag must not exist yet: `git rev-parse -q --verify "refs/tags/$next"` must print nothing.

## 3. Tag and push

Tag the commit that was checked in step 1, and say which commit it is:

```sh
git tag -a "$next" -m "Prerelease $next" HEAD
git push origin "$next"
```

## 4. Watch the run and report

```sh
run_id="$(gh run list --workflow release.yml --limit 1 --json databaseId --jq '.[0].databaseId')"
gh run watch "$run_id" --exit-status
```

If the run succeeds, print the release URL:

```sh
gh release view "$next" --json url --jq .url
```

Confirm it is marked as a prerelease with `gh release view "$next" --json isPrerelease`.

If the run fails, show only the failing step's log, not the whole log:

```sh
gh run view "$run_id" --log-failed | tail -n 60
```

Report the failure and stop. Do not delete or move the tag, and do not retry, unless the user asks.
Deleting a published tag or release is the user's decision.

## Report

Give the tag name, the commit it points to, the run result, and the release URL. Say plainly if the
run failed.

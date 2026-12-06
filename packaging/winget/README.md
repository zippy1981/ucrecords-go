# winget package

These templates make a winget manifest for `zippy1981.ucr`, which installs `ucr.exe` from the
`ucr-vX.Y.Z-windows-x86_64.zip` asset of a GitHub release. The templates are in `templates/`, and
`render.sh` fills them in for one release.

Winget can only install a version that has a release, so run this after a `v` release exists
(`create-release`). Prereleases (`pre-release-NNN`) are not packaged.

## 1. Make the release

Create a `vX.Y.Z` release with the `create-release` skill, and wait for the Release workflow to publish
its assets. Check that `ucr-vX.Y.Z-windows-x86_64.zip` is attached.

## 2. Render the manifests

On Linux or macOS, from the repository root:

```sh
packaging/winget/render.sh vX.Y.Z
```

This downloads the zip, computes its SHA-256 and writes three files to
`manifests/z/zippy1981/ucr/X.Y.Z/`:

- `zippy1981.ucr.yaml` (version)
- `zippy1981.ucr.installer.yaml` (zip, portable, `ucr.exe` with the `ucr` command alias)
- `zippy1981.ucr.locale.en-US.yaml` (name, description, license, links)

On Windows, render by hand: download the zip, get the hash with
`Get-FileHash -Algorithm SHA256 ucr-vX.Y.Z-windows-x86_64.zip`, and copy the templates, replacing
`@VERSION@` (X.Y.Z), `@TAG@` (vX.Y.Z) and `@SHA256@` (the hash).

## 3. Check the manifests on Windows

```powershell
winget validate --manifest manifests\z\zippy1981\ucr\X.Y.Z
winget settings --enable LocalManifestFiles      # once, to install from a local folder
winget install --manifest manifests\z\zippy1981\ucr\X.Y.Z
ucr version
winget uninstall zippy1981.ucr
```

`winget validate` must pass with no errors before submitting.

## 4. Submit to the community repository

The community repository is [microsoft/winget-pkgs](https://github.com/microsoft/winget-pkgs). Its
bot checks each pull request, and a maintainer merges it.

1. Fork `microsoft/winget-pkgs` on GitHub and clone your fork.
2. Create a branch, for example `zippy1981.ucr-X.Y.Z`.
3. Copy the folder `manifests/z/zippy1981/ucr/X.Y.Z/` into the same path in the fork:
   `manifests/z/zippy1981/ucr/X.Y.Z/`. The first letter of the publisher path is lower case.
4. Commit and push the branch to your fork.
5. Open a pull request against `microsoft/winget-pkgs`. The title is
   `New package: zippy1981.ucr version X.Y.Z` for the first version, and
   `New version: zippy1981.ucr version X.Y.Z` after that.
6. Read the bot's comments. Fix what it reports in the manifests (usually the hash, a URL or a missing
   field), push again, and wait for the checks to pass.

Alternatively, [wingetcreate](https://github.com/microsoft/winget-create) can create the manifests and
open the pull request for you. Run `wingetcreate --help` for its commands.

## Keeping it current

Each release needs a new version folder. Run `render.sh` for the new tag and submit it as
`New version`. The templates do not change between releases unless the description or the executable
name does.

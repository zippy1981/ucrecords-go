# Security policy

## Reporting a vulnerability

Report it privately: open the **Security** tab of this repository and choose **Report a vulnerability**.
Do not open a public issue for a vulnerability.

Include the `ucr` version (`ucr --version`), the platform, and the steps that show the problem. Do not
send a copy of the published database or any passage text that is not needed to show the problem.

## Scope

`ucr` reads a published SQLite database and never writes to it. A report about the database contents
(for example, a passage that shows a private address) belongs to the pipeline repository,
`zippy1981/union-county-records`, and can be reported the same way there.

## Supported versions

Only the latest `pre-release-NNN` and `vX.Y.Z` release receives fixes.

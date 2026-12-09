# Security policy

## Supported versions

Security fixes are applied to `main` and published in the next container and source release:

| Version | Supported |
| --- | --- |
| `main` / latest `0.x` release | Yes |
| Older releases | No |

## Reporting a vulnerability

Use GitHub's [private vulnerability reporting form](https://github.com/Scetrov/tinysurge-discord/security/advisories/new). Sign in to GitHub to submit a report. Do not open a public issue, discussion, or pull request for a suspected vulnerability.

In the private report, include:

- The affected release tag, container digest, or commit SHA.
- A description of the impact (for example SSRF bypass, secret exposure, or denial of service via crafted HTML/RSS input).
- Minimal steps or a local HTML/JSON fixture to reproduce the issue.

Do not include real API keys, Discord bot tokens, or private endpoint details. Use the private advisory thread for follow-up and coordinated disclosure.

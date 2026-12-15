# Security policy

## Supported versions

| Version | Supported |
| --- | --- |
| 1.0.x | Yes |
| Earlier development builds | No |

Fixes are released as new patch versions; there are no backports.

## Reporting a vulnerability

Please report privately rather than in a public issue.

1. Preferred: on GitHub, open the repository's **Security** tab and choose
   **Report a vulnerability** (private vulnerability reporting).
2. If that option is not shown, open a public issue titled "Security contact
   request" **without any details**, and you will be given a private way to
   send them.

Include the version (`pulse-server version`, `pulse-agent version`), your
platform, the steps to reproduce and what an attacker gains. You can expect
an acknowledgement within a week and a fix or a decision, with the reasoning,
within 90 days. Reporters are credited in the changelog unless they prefer
not to be.

## Scope

In scope: `pulse-server`, `pulse-agent`, the dashboard, and the build and
release scripts in this repository.

PULSE is designed for a single owner on a trusted machine or network; the
assumptions and known residual risks are listed in
[docs/security/threat-review.md](docs/security/threat-review.md). A report
that one of the listed outstanding items is exploitable in a way the review
does not describe is still welcome.

Out of scope: attacks that need the owner's password, write access to the
server's data directory or the agent's configuration directory (these are
equivalent to owning the installation), and denial of service by an attacker
who can already reach the server's port with unlimited traffic.

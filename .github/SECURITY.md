# Security Policy

## Reporting a vulnerability

**Do not open a public GitHub issue for a security vulnerability.**

Report it privately, either through [GitHub's private vulnerability reporting](https://github.com/barbacane-dev/terraform-provider-burst/security/advisories/new) or by email to **security@barbacane.dev**.

Please include:

- A description of the vulnerability and its impact
- Steps to reproduce it
- The affected version or commit
- A suggested fix, if you have one

## Response

- **Acknowledgement:** within 48 hours
- **Initial assessment:** within 7 days
- **Fix:** critical vulnerabilities are targeted within 30 days

We credit reporters in the security advisory unless you prefer to remain anonymous, and ask that you allow reasonable time for a fix before public disclosure.

## Supported versions

Security fixes are released for the latest minor version.

## Scope

In scope: the provider in this repository and the releases built from it.

Out of scope: vulnerabilities in Burst itself (report those to the [Burst project](https://github.com/barbacane-dev/burst/security)), in OpenTofu, Terraform or other third-party dependencies.

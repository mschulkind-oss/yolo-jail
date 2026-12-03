# Security Policy

yolo-jail runs autonomous coding agents next to your credentials, so security reports are welcome.

## Reporting a vulnerability

Please report privately and do not open a public issue.

Use GitHub's [private vulnerability reporting](https://github.com/mschulkind-oss/yolo-jail/security/advisories/new)
for this repository. Include the setup (`podman-self`, `seatbelt-self` and so on), the yolo version,
and the smallest steps that reproduce the problem.

This policy complements the organization's
[security policy](https://github.com/mschulkind-oss/.github/blob/main/SECURITY.md), which also
applies to this repository.

## What counts

yolo defends against a misguided agent, not a determined adversary. The
[security and threat model](userguide/guides/security-and-threat-model.md) states what yolo protects
against and what it does not, including each limit. A way past a protection listed there is a
vulnerability; a limit listed under what yolo does not protect against is not.

## Supported versions

Fixes go to the latest release.

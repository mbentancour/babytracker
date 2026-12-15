# Security

## Reporting a vulnerability

Please report security problems privately, not in a public issue: on the repository's [Security tab](https://github.com/mbentancour/babytracker/security), choose **Report a vulnerability**.

It helps to include the BabyTracker version, how it is installed (Pi image, Home Assistant add-on, Proxmox, Kubernetes, Docker Compose or manual) and the steps that show the problem.

## Supported versions

Security fixes go into the latest release.

## Verifying a download

The release binaries, the LXC template, the Pi image and the container image are published with a build provenance attestation: a signed statement of which workflow run in this repository built them, and from which commit. To check one with the [GitHub CLI](https://cli.github.com/):

```bash
gh attestation verify babytracker-linux-amd64 --repo mbentancour/babytracker
gh attestation verify oci://ghcr.io/mbentancour/babytracker:latest --repo mbentancour/babytracker
```

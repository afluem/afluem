# Security policy

Report vulnerabilities privately: open the repository's **Security** tab
and choose **Report a vulnerability**. Include the version, the
configuration involved and the steps to reproduce.

Only the latest release receives fixes. Images are signed with cosign
(keyless, through GitHub OIDC) and carry an SBOM and build provenance.
Verify an image with the GitHub CLI:

```
gh attestation verify oci://ghcr.io/afluem/afluem:v0.1.0 --repo afluem/afluem
```

The admin port (9090) serves metrics and readiness without
authentication: keep it on a private network.

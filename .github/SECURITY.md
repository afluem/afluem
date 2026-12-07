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

The Helm chart is signed and attested the same way, and pins the image of
its release by digest:

```
gh attestation verify oci://ghcr.io/afluem/charts/afluem:0.1.0 --repo afluem/afluem
cosign verify ghcr.io/afluem/charts/afluem:0.1.0 \
  --certificate-identity-regexp '^https://github.com/afluem/afluem/\.github/workflows/release\.yml@' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

The admin port (9090) serves metrics and readiness without
authentication: keep it on a private network. The compose file binds it
to 127.0.0.1, and the chart's NetworkPolicy (`networkPolicy.enabled`)
admits it only from `networkPolicy.metricsFrom`.

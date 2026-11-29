# Security policy

Report suspected vulnerabilities privately through GitHub's "Report a
vulnerability" button on the Security tab, or by email to
`security@johanneskueber.com`. Do not open public issues for security reports.

Reports are acknowledged within a few days. The supported version is the latest
release.

The webhook holds KAS credentials and can change every DNS record in the
account's zones. It listens on loopback for external-dns by default; do not
expose `WEBHOOK_ADDRESS` outside the pod — the protocol has no authentication.
Vulnerabilities in the KAS service itself go to all-inkl.com directly;
vulnerabilities in external-dns go to the external-dns project.

Images are signed with cosign (keyless, GitHub OIDC). Verify an image before
deploying it:

```sh
cosign verify ghcr.io/johnnycube/external-dns-webhook-all-inkl:<tag> \
  --certificate-identity-regexp '^https://github.com/johnnycube/external-dns-webhook-all-inkl/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

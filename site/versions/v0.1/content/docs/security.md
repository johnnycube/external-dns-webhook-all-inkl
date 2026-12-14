---
title: KAS credentials, network and image signature
linkTitle: Credentials and security
weight: 90
description: Which KAS login the all-inkl.com webhook for external-dns needs, the password from a file, what the pod may reach, and how to verify the image signature.
---

external-dns-webhook-all-inkl logs in to the KAS API with a KAS login and its password. The same login also manages the
mailboxes, databases and FTP users of the account, so the password deserves more care than its use for DNS suggests.

## The KAS login

`KAS_LOGIN` is the login of the customer panel, `w` and digits, for example `w0123456`. It is not a mail address or an FTP
user.

A subaccount in KAS has a login of its own and sees only its own domains. If the domain belongs to one, use that login.
The webhook can then not reach the zones of the main account, whatever the filter says. The subaccount needs the right to
edit DNS settings.

Two-factor authentication has to be off for the login, because the webhook has no setting for a PIN. The README says
that the KAS API has to be enabled for the account.

`KAS_AUTH_TYPE` is `plain` by default: the password itself goes over the TLS connection. `sha1` sends its digest, which is
worth as much to anyone who reads it, and which some accounts refuse with `kas_auth_type_disabled`. There is no reason
to change the default.

## The password from a file

A variable can be read by everybody who may run `kubectl exec` or look into the process. A mounted file keeps the password
out of the environment. In the values of the chart, replace the entry `KAS_PASSWORD`:

```yaml {filename="values.yaml"}
provider:
  webhook:
    env:
      # … KAS_LOGIN, DOMAIN_FILTER and DRY_RUN as before …
      - name: KAS_PASSWORD_FILE
        value: /etc/allinkl-kas/password
    extraVolumeMounts:
      - name: allinkl-kas
        mountPath: /etc/allinkl-kas
        readOnly: true

extraVolumes:
  - name: allinkl-kas
    secret:
      secretName: allinkl-kas
```

If both are set, the file wins.

The webhook reads the password once, when it starts. To change it:

1. Change the password in KAS.
2. Update the Secret.
3. Run `kubectl -n external-dns rollout restart deploy/external-dns`.

Between the first step and the last, each run fails with
[`kas_login_incorrect`](/docs/troubleshooting#authentication-failed-kas_login_incorrect) and changes nothing.

## Who can write records

Everybody who may create an Ingress, a Service or a route in the cluster can publish a name in your domain, and with
`sync` also remove it. Limit that with the [domain filter](/docs/what-it-changes#the-domain-filter), with a
[label](/docs/sources#choose-which-objects-count), or with an admission policy of your own.

## Network

| Direction | Port | What |
|---|---|---|
| out, webhook | TCP 443 | `kasapi.kasserver.com`, the KAS API |
| out, both | UDP and TCP 53 | the DNS server of the cluster |
| in, webhook | TCP 8080 | `/healthz` and `/readyz` for the kubelet, `/metrics` for your monitoring |
| in, external-dns | TCP 7979 | `/healthz` for the kubelet, `/metrics` for your monitoring |
| inside the pod | TCP 8888, on 127.0.0.1 | external-dns calls the webhook |
| out, external-dns | TCP 443 | the Kubernetes API |

Leave `WEBHOOK_ADDRESS` on the loopback interface. The protocol has no login, and the webhook writes what it is sent, to
every name inside `DOMAIN_FILTER`.

The webhook takes a proxy from `HTTPS_PROXY` and `NO_PROXY`. It accepts TLS 1.2 or newer.

## Verify the image

The release workflow on GitHub signs the image without a key of its own, through GitHub's identity. With
[cosign](https://docs.sigstore.dev/cosign/system_config/installation/):

```sh
cosign verify ghcr.io/johnnycube/external-dns-webhook-all-inkl:v{{< version >}} \
  --certificate-identity 'https://github.com/johnnycube/external-dns-webhook-all-inkl/.github/workflows/docker.yaml@refs/tags/v{{< version >}}' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

The output begins like this and ends with the digest that was signed:

```text
Verification for ghcr.io/johnnycube/external-dns-webhook-all-inkl:v{{< version >}} --
The following checks were performed on each of these signatures:
  - The cosign claims were validated
  - Existence of the claims in the transparency log was verified offline
  - The code-signing certificate was verified using trusted certificate authority certificates
```

To run exactly this image, pin that digest, `docker-manifest-digest` in the output, in the values of the chart:

```yaml {filename="values.yaml"}
provider:
  webhook:
    image:
      tag: v{{< version >}}@sha256:<digest>
```

The image also has a build provenance:

```sh
gh attestation verify -R johnnycube/external-dns-webhook-all-inkl \
  oci://ghcr.io/johnnycube/external-dns-webhook-all-inkl:v{{< version >}}
```

It is built for `linux/amd64` and `linux/arm64`, contains one binary and no shell, and runs as the user 65532.

## Report a vulnerability

Write to `security@johanneskueber.com`. Please do not open a public issue.

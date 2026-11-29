# external-dns-webhook-all-inkl

An [external-dns](https://kubernetes-sigs.github.io/external-dns/) webhook
provider for zones hosted at all-inkl.com. It runs as a sidecar of
external-dns and manages DNS records through the KAS API, using
[kasapi](https://github.com/johnnycube/kasapi).

Unofficial project, not affiliated with all-inkl.com.

## Install

The webhook needs no chart of its own — the official external-dns chart runs
it as a sidecar. [deploy/external-dns-values.yaml](deploy/external-dns-values.yaml)
is a complete starting point.

```sh
kubectl create namespace external-dns
kubectl -n external-dns create secret generic allinkl-kas \
  --from-literal=login='<KAS_LOGIN>' --from-literal=password='<KAS_PASSWORD>'
helm upgrade --install external-dns external-dns \
  --repo https://kubernetes-sigs.github.io/external-dns/ \
  -n external-dns -f deploy/external-dns-values.yaml
```

Use a KAS account that holds the domains — a sub-account sees only the domains
assigned to it, and calls for any other zone fail with `zone_not_found`. The
KAS API must be enabled for the account, and a two-factor account cannot be
used: the webhook has nobody to ask for the one-time PIN.

## Configuration

All settings are environment variables.

- **`KAS_LOGIN`** — KAS login, e.g. `w0123456`. Required.
- **`KAS_PASSWORD`** / **`KAS_PASSWORD_FILE`** — the password, or a file
  holding it. The file wins when both are set — it keeps the secret out of the
  process environment.
- **`KAS_AUTH_TYPE`** — `plain` (default) or `sha1`. Many accounts have sha1
  session auth disabled.
- **`DOMAIN_FILTER`** — comma-separated domains to manage. Empty manages every
  domain of the account. A filter on a subdomain such as `lan.example.com`
  still reads the `example.com` zone, because KAS keeps subdomain records in
  the parent zone.
- **`EXCLUDE_DOMAIN_FILTER`** — comma-separated domains to leave alone.
- **`ZONE_CACHE_TTL`** — how long the domain list is reused (default `1h`).
  Domains change rarely; caching saves a `get_domains` call per sync.
- **`REQUEST_TIMEOUT`** — upper bound for one sync or one change set (default
  `5m`). Keep the external-dns `--webhook-provider-read-timeout` plus
  `--webhook-provider-write-timeout` above it.
- **`DRY_RUN`** — `true` logs the KAS calls a change set would make without
  making them.
- **`WEBHOOK_ADDRESS`** — webhook listen address (default `127.0.0.1:8888`).
  Loopback suffices because external-dns shares the pod's network namespace.
- **`HEALTH_ADDRESS`** — `/healthz` and `/readyz` listen address (default
  `:8080`, the port the chart's probes use).
- **`LOG_LEVEL`** — `debug`, `info` (default), `warn` or `error`.
- **`LOG_FORMAT`** — `text` (default) or `json`.

## How records map

external-dns works with endpoints — one name and type with a set of targets.
KAS stores one record per value. The webhook groups records into endpoints on
read and, on write, diffs the desired targets against a fresh read of the
zone. A record that has to change and a value that has to appear become one
`update_dns_settings` call rather than a delete plus an add.

- **Zones.** Every KAS domain is one zone; a subdomain has none of its own.
  `app.lan.example.com` becomes the record `app.lan` in `example.com`.
- **Types.** A, AAAA, CNAME, MX, NS, SRV and TXT. Other types, and records KAS
  marks read-only such as the default NS set, are neither reported nor
  touched.
- **MX and SRV.** The priority goes into `record_aux`; the rest of the target
  into `record_data`.
- **Host names** are written with a trailing dot — KAS, like a zone file,
  reads a name without one as relative to the zone.
- **TXT** values are stored without the surrounding quotes and reported with
  them, the form the external-dns TXT registry writes.
- **TTL.** KAS has no per-record TTL. The webhook drops TTLs and
  provider-specific settings in `AdjustEndpoints`, so external-dns does not
  plan an update on every sync.

A failed call does not stop the rest of a change set; the errors are returned
together and external-dns retries on its next sync.

## Rate limits

Every KAS response carries a flood-protection delay the next call must wait
out, which kasapi honors. A sync costs one `get_dns_settings` per zone in
scope, and a change set one call per record changed — the TXT registry adds an
ownership record for each managed name. The example values therefore sync
every 5 minutes instead of every minute, and narrowing `DOMAIN_FILTER` to the
domains you manage keeps each sync short.

## Development

```sh
make test     # unit tests against an in-process fake KAS
make check    # lint, tests, coverage, audit, build, fleetlint
make image    # container image
```

In the parent workspace, `go.work` lists this module, so local builds use the
sibling `kasapi` checkout; CI builds against the version in `go.mod`.

## Status

Covered by unit tests against a stateful fake of the KAS API. Not yet run
against a live account. Two behaviours rest on assumptions that need checking
there: that KAS returns CNAME, MX and NS data with the trailing dot as written,
and that the SRV priority belongs in `record_aux`, with weight, port and host
in `record_data`.

# external-dns-webhook-all-inkl

An [external-dns](https://kubernetes-sigs.github.io/external-dns/) webhook
provider for zones hosted at all-inkl.com. It runs as a sidecar of
external-dns and manages DNS records through the KAS API, using
[kasapi](https://github.com/johnnycube/kasapi).

Documentation: <https://allinkl.johanneskueber.com/external-dns/>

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
- **`DOMAIN_FILTER`** — comma-separated domains to manage. Required — a
  missing setting would otherwise put every domain of the account under
  external-dns. A filter on a subdomain such as `lan.example.com` still reads
  the `example.com` zone, because KAS keeps subdomain records in the parent
  zone.
- **`EXCLUDE_DOMAIN_FILTER`** — comma-separated domains to leave alone.
  Optional.
- **`ZONE_CACHE_TTL`** — how long the domain list is reused (default `1h`).
  Domains change rarely; caching saves a `get_domains` call per sync.
- **`REQUEST_TIMEOUT`** — upper bound for one sync or one change set (default
  `5m`). Keep the external-dns `--webhook-provider-read-timeout` plus
  `--webhook-provider-write-timeout` above it.
- **`DRY_RUN`** — `true` logs the KAS calls a change set would make without
  making them.
- **`WEBHOOK_ADDRESS`** — webhook listen address (default `127.0.0.1:8888`).
  Loopback suffices because external-dns shares the pod's network namespace.
- **`HEALTH_ADDRESS`** — `/healthz`, `/readyz` and `/metrics` listen address
  (default `:8080`, the port the chart's probes and ServiceMonitor use).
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
- **Types.** A, AAAA, CNAME, MX, NS, SRV and TXT. Other types such as CAA and
  PTR, and records KAS marks read-only such as the default NS set, are
  neither reported nor touched.
- **MX and SRV.** The priority goes into `record_aux`; the rest of the target
  into `record_data`.
- **Host names** are written with a trailing dot — KAS, like a zone file,
  reads a name without one as relative to the zone.
- **TXT** values are stored without the surrounding quotes and reported with
  them, the form the external-dns TXT registry writes. A value longer than
  255 characters — one DNS string — is rejected with an error rather than
  written, since KAS may store it in a form that reads back differently.
- **TTL.** KAS has no per-record TTL. The webhook drops TTLs and
  provider-specific settings in `AdjustEndpoints`, so external-dns does not
  plan an update on every sync.

- **Duplicates.** Two KAS records with the same name, type and value are one
  target to external-dns. A change to that name deletes the extra copy.

A name outside `DOMAIN_FILTER` is never reported to external-dns, and a change
to it is refused with an error.

**Ownership.** external-dns marks its records with TXT records and takes a
record without one for somebody else's, for good. The webhook therefore leaves
no record without the mark external-dns sends for it: marks are written first
and deleted last, a record is not written when its mark was refused or failed,
and a mark stays when its record could not be deleted. The next sync tries
again. If one of two records of a name, say the A beside an AAAA, could not be
deleted, the mark of the other can stay behind; it does no harm as long as you
do not create that record by hand.

Use external-dns 0.18 or newer. Older versions write two marks for each record;
without a prefix, one of the two for the domain itself lies outside the zone,
and the webhook then refuses the record.

The mark of `example.com` itself is `a-example.com` by default, which lies
outside the zone, so the domain itself cannot be managed. The same holds for
the name of a filter on a subdomain. Set `txtPrefix: "edns-%{record_type}."` in
external-dns before its first sync, as the example values do; a later change
orphans the existing records.

A failed call does not stop the rest of a change set; the errors are returned
together and external-dns retries on its next sync.

Reading records is all-or-nothing: when one zone cannot be read, the whole read
fails and external-dns skips that sync rather than plan against a view in which
the zone's records — its ownership records included — are missing.

## Rate limits

Every KAS response carries a flood-protection delay the next call must wait
out, which kasapi honors. A sync costs one `get_dns_settings` per zone in
scope, and a change set one call per record changed — the TXT registry adds an
ownership record for each managed name. The example values therefore sync
every 5 minutes instead of every minute, and narrowing `DOMAIN_FILTER` to the
domains you manage keeps each sync short.

## Metrics

`/metrics` on `HEALTH_ADDRESS` serves Prometheus metrics. With the chart, set
`serviceMonitor.enabled: true` and it scrapes the webhook container as well.
The names are stable.

- **`allinkl_webhook_kas_requests_total{action, result}`** — KAS calls by
  action (`get_domains`, `get_dns_settings`, `add_dns_settings`,
  `update_dns_settings`, `delete_dns_settings`) and result (`success`,
  `error`).
- **`allinkl_webhook_kas_request_duration_seconds{action}`** — histogram of
  call duration. It includes the wait for the previous call's flood delay,
  which is most of the time a sync takes.
- **`allinkl_webhook_operations_total{operation, result}`** — `records` and
  `apply_changes` calls from external-dns by result. An `error` here is a
  sync that did not complete.
- **`allinkl_webhook_build_info{version}`** — always 1.
- The standard `go_*` and `process_*` metrics.

A dry run still reads the zones, and those KAS calls are counted. It writes nothing,
so the counters of the writing actions stay as they are.

## Development

```sh
make test     # unit tests against an in-process fake KAS
make check    # lint, tests, coverage, audit, build, fleetlint
make image    # container image
```

The module is not part of the workspace `go.work`; the Makefile sets
`GOWORK=off`.

## Live test

The unit tests run against a fake KAS. The live test writes real records to
a KAS zone and checks that each one reads back in the form the webhook plans
with — a record that reads back differently would be rewritten on every
sync. It covers A, AAAA, CNAME, MX, NS, SRV, a quoted TXT, a TXT over 255
characters, a wildcard name and a TXT at the apex, and logs what KAS stored
for each.

```sh
export KAS_LOGIN=w0123456
export KAS_PASSWORD_FILE=~/.config/kas/password   # or KAS_PASSWORD
export TEST_ZONE_NAME=example.com                  # default openbeehive.org
make test-live
```

- **`TEST_ZONE_NAME`** — a zone of the account (default `openbeehive.org`).
- **`TEST_RECORD_PREFIX`** — the label every test record starts with (default
  `_edns-verify`). The apex TXT carries it in its value instead.
- **`KAS_AUTH_TYPE`** — as for the webhook.

Each record is deleted when its case ends, failed or not. A run also deletes
any record carrying the prefix that an aborted earlier run left behind, so it
is safe to repeat. It makes about 25 KAS calls and takes a minute or two
because of the flood delay.

## Status

Covered by unit tests against a stateful fake of the KAS API. Not yet run
against a live account. The record format rests on assumptions the live test
settles: that KAS returns CNAME, MX and NS data with the trailing dot as
written, that the SRV priority belongs in `record_aux` with weight, port and
host in `record_data`, that TXT values round-trip without their quotes, and
that wildcard and apex names are stored as written.

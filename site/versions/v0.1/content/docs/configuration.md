---
title: Configuration of external-dns-webhook-all-inkl
linkTitle: Configuration
weight: 100
description: Every environment variable of the all-inkl.com webhook for external-dns with its default, the external-dns settings that matter, and the HTTP endpoints.
---

external-dns-webhook-all-inkl is configured with environment variables only. It has no config file, and one flag:
`--version` prints the version and exits. A wrong value stops the start with a message that lists all mistakes at once.

## Environment variables of the webhook

Set them under `provider.webhook.env` in the values of the chart.

| Variable | Default | Effect |
|---|---|---|
| `KAS_LOGIN` | none, required | [KAS login](/docs/security#the-kas-login), such as `w0123456` |
| `KAS_PASSWORD` | none | Password of the login. This or `KAS_PASSWORD_FILE` is required |
| `KAS_PASSWORD_FILE` | none | Path of a [file with the password](/docs/security#the-password-from-a-file). Wins over `KAS_PASSWORD`. Space and line ends around the password are removed |
| `KAS_AUTH_TYPE` | `plain` | `plain` sends the password, `sha1` its SHA1 digest |
| `DOMAIN_FILTER` | empty: all domains of the login | Domains to manage, separated by commas. Each one includes what is below it. [Always set it](/docs/what-it-changes#the-domain-filter) |
| `EXCLUDE_DOMAIN_FILTER` | empty | Domains to leave out, separated by commas, also parts of a domain in `DOMAIN_FILTER` |
| `DRY_RUN` | `false` | `true` logs the changes and [does not make them](/docs/what-it-changes#dry-run) |
| `ZONE_CACHE_TTL` | `1h` | How long the list of domains is kept. `0s` reads it every time |
| `REQUEST_TIMEOUT` | `5m` | Longest time for reading all records, and for one change set. See [timeouts](/docs/sync-interval#the-three-timeouts) |
| `WEBHOOK_ADDRESS` | `127.0.0.1:8888` | Address for external-dns |
| `HEALTH_ADDRESS` | `:8080` | Address for the probes |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. `debug` adds the list of zones each time it is loaded |
| `LOG_FORMAT` | `text` | `json` writes JSON |

Durations are written like `30s`, `5m` or `1h`. A number without a unit is refused, except `0`. `DRY_RUN` takes `true`, `false`, `1`
and `0`, not `yes`. Do not set `REQUEST_TIMEOUT` to `0`: the work may
then take five minutes, but the answer to external-dns is cut off after 30 seconds.

`LOG_LEVEL` and `LOG_FORMAT` do not reach every line. A mistake in these variables is logged before the format is set, as
[`ERROR webhook exited`](/docs/troubleshooting#kas_login-is-required) in plain text. Errors of a whole request, such as
`Failed to get Records`, come from the external-dns library and are always written as text.

`KAS_API_ENDPOINT` and `KAS_AUTH_ENDPOINT` replace the addresses of the KAS API. They exist for tests against a fake and
are no supported setting. An address that does not begin with `https` is accepted on the loopback interface only.

## Settings of external-dns

These are values of the chart. For [plain manifests](/docs/manifests), the flags have the same names in lower case with
hyphens, `--txt-owner-id` for `txtOwnerId`. `provider.name` is `--provider` there, `domainFilters` is
`--domain-filter`, and `triggerLoopOnEvent` is `--events`.

| Value | Recommended | Why |
|---|---|---|
| `provider.name` | `webhook` | |
| `provider.webhook.securityContext.runAsUser` | `65532` | [The pod does not start without it](/docs/troubleshooting#container-has-runasnonroot-and-image-has-non-numeric-user) |
| `domainFilters` | as `DOMAIN_FILTER` | A name has to match both |
| `policy` | `upsert-only` at first | [Policies](/docs/what-it-changes#policies). Required, without a default |
| `managedRecordTypes` | `[A, AAAA, CNAME, MX, SRV, TXT, NS]` | [No CNAME beside MX and TXT](/docs/what-it-changes#a-cname-beside-mx-and-txt-records). The default is A, AAAA and CNAME |
| `registry` | `txt` | [Never `noop`](/docs/what-it-changes#never-without-a-registry) |
| `txtOwnerId` | one per cluster | The default is `default`. Do not change it later |
| `txtPrefix` | `edns-%{record_type}.` for the domain itself | [Set it before the first record](/docs/ownership#records-for-the-domain-itself) |
| `interval` | `5m` | The default is one minute |
| `triggerLoopOnEvent` | `true`, if you want new names sooner | Only [with a minimum distance](/docs/sync-interval#changes-sooner-than-every-five-minutes) |
| `extraArgs.webhook-provider-read-timeout` | `1m` | The default is five seconds |
| `extraArgs.webhook-provider-write-timeout` | `5m` | The default is ten seconds |

Do not set `dry-run` in `extraArgs`. It has [no effect on a webhook](/docs/what-it-changes#dry-run).

## HTTP endpoints

On `WEBHOOK_ADDRESS`, for external-dns only:

| Request | Answer |
|---|---|
| `GET /` | the domain filter, for example `{"include":["example.org"]}` |
| `GET /records` | all managed records, or 500 |
| `POST /adjustendpoints` | the endpoints in the form that KAS can store, without TTL |
| `POST /records` | writes a change set; 204, or 500 if a single call failed |

The content type is `application/external.dns.webhook+json;version=1`. A body of more than 8 MiB is refused with 413.

On `HEALTH_ADDRESS`:

| Request | Answer |
|---|---|
| `GET /healthz`, `GET /readyz` | `ok`, as long as the process runs |

Version 0.1.0 has no `/metrics`. [Operations](/docs/operations#metrics) says what to watch.

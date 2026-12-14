---
title: Monitor, update and remove external-dns
linkTitle: Operations
weight: 110
description: What the logs, probes and metrics of external-dns with the all-inkl.com webhook tell you, when a restart is safe, and how to update or remove both.
---

external-dns-webhook-all-inkl keeps nothing on disk. All state is in the zone, so you can delete the
pod or install everything again.

## Logs

The webhook logs one line for each record it changes. This is your history of the zone:

```console
$ kubectl -n external-dns logs deploy/external-dns -c webhook
time=2026-12-13T00:23:38.710Z level=INFO msg=applied action=update zone=example.org name=app type=A data=192.0.2.83 id=1011
```

`action` is `create`, `update` or `delete`, `id` the number of the record in KAS, empty for a new one. A call that failed
is logged as `KAS call failed` with the fault.

external-dns logs `All records are already up to date` after each run without changes. After an error it logs
`Failed to do run once: soft error` and tries again in the next interval. The reason stands in the log of the webhook.

## Health

`/healthz` and `/readyz` on port 8080 answer as long as the process runs. They do not ask KAS, because every call costs a
pause, and a restart would not repair KAS. A wrong password or an outage at all-inkl.com therefore leaves the pod
`Ready`. You see it in the metrics.

## Metrics

Both containers have metrics in the Prometheus format. For the Prometheus Operator, `serviceMonitor.enabled: true` in the
values of the chart creates a target for each of them.

The webhook serves its own on port 8080 under `/metrics`:

| Metric | What it counts |
|---|---|
| `allinkl_webhook_operations_total{operation, result}` | calls from external-dns: `records` reads the zones, `apply_changes` writes a change set. `result` is `success` or `error`. Alert on an increase of `error` |
| `allinkl_webhook_kas_requests_total{action, result}` | calls to KAS, by action: `get_domains`, `get_dns_settings`, `add_dns_settings`, `update_dns_settings` and `delete_dns_settings` |
| `allinkl_webhook_kas_request_duration_seconds{action}` | histogram of the duration of a KAS call. The [pause that KAS demands](/docs/sync-interval) is part of it, and most of it |
| `allinkl_webhook_build_info{version}` | always 1; the version is in the label |

A failed write of a single record counts as an `error` of the whole `apply_changes`. All label values exist from the start
with 0, so an alert also sees the first error. A dry run makes no calls that write, and the counters of those stay as they
are. The usual `go_*` and `process_*` metrics are there as well.

external-dns counts the calls it makes to the webhook, on port 7979 under `/metrics`:

| Metric | Watch for |
|---|---|
| `external_dns_controller_last_sync_timestamp_seconds` | the time of the last complete run. Alert when it is older than a few intervals |
| `external_dns_controller_consecutive_soft_errors` | failed runs in a row, 0 when all is well |
| `external_dns_webhook_provider_records_errors_total` | the zone could not be read |
| `external_dns_webhook_provider_applychanges_errors_total` | a change set failed at least in part. The next run tries again |
| `external_dns_registry_skipped_records_owner_mismatch_per_sync` | names that the cluster wants with a type that external-dns may not add, because it does not own the name |

## Restart

You can restart the pod at any time. The webhook waits ten seconds for a change set that is running and is then gone, with
the rest of the list unwritten. The next run writes the rest, and no record is left
[without its ownership record](/docs/ownership#when-an-ownership-record-is-missing). Under `policy: sync`, a name whose type
changes is deleted first and created after that. If the restart falls in between, it does not resolve until the next run.

Run one pod at a time. The chart allows no second replica and uses the strategy `Recreate`.

## Update

Read the [release notes](https://github.com/johnnycube/external-dns-webhook-all-inkl/releases), change
`provider.webhook.image.tag`, and run `helm upgrade`. The version that runs is in the first line of the log.

| Tag | What it is |
|---|---|
| `v{{< version >}}` | one release. Use this, or [pin the digest](/docs/security#verify-the-image) as well |
| `vX.Y`, `vX` | the newest release of that minor or major version |
| `latest` | the newest release. A restart of the pod can bring the next one, with its breaking changes |
| `sha-…` | a build of unreleased code, named after its commit |

external-dns and its chart have versions of their own. These docs were tested with external-dns 0.24.0 and the chart
1.24.0. Use external-dns 0.18 or newer: older versions write two ownership records for each record, and the webhook
refuses the record if one of the two is refused. Read its notes before an update; 0.22, for example,
[renamed the annotations](/docs/sources#the-annotation-prefix).

With a new version of either one, set `DRY_RUN` to `"true"` once more and compare. A run that wants to change nothing is
the sign that all is well.

## Update from 0.1.0

Check four things in your values before you change the tag:

1. Set `DOMAIN_FILTER` in the environment of the webhook. It
   [does not start without it](/docs/troubleshooting#domain_filter-is-required).
2. Leave `txtPrefix` as it is, also if you have none. The one in the [installation](/docs/getting-started#write-valuesyaml)
   and in the example file of the repository is for new installations. If you take it over, external-dns
   [lets go of all its records](/docs/ownership#records-for-the-domain-itself).
3. Set [`managedRecordTypes`](/docs/what-it-changes#a-cname-beside-mx-and-txt-records) if you have not, so that external-dns
   writes no CNAME beside your MX and TXT records. Names that external-dns already owns stay under its management. A new
   name that has a record of yours with one of these types no longer gets an A or AAAA record.
4. If your tag is `main`, change it. That tag gets no new builds any more.

After the update, look for these:

- The log names the domain itself with `outside the domain filter`. Version 0.1.0 wrote such a record without an owner, and
  now [it is refused](/docs/ownership#records-for-the-domain-itself). A record that 0.1.0 has written stays, and you get no
  error for it.
- Records without an ownership record, left by a failed or interrupted change set of 0.1.0. The update does not
  repair them. [This command](/docs/ownership#when-an-ownership-record-is-missing) finds them.
- A TXT value of more than 255 characters. One that 0.1.0 has written stays as long as it does not change. A new or changed
  one [is refused](/docs/record-types).
- The target of the chart's ServiceMonitor for port 8080 answers now. Remove an exception you made for it in your alerts.

The `runAsUser` and `runAsGroup` that the webhook 0.1.0 needed under `provider.webhook.securityContext` can stay or go.

## Remove it

```sh
helm -n external-dns uninstall external-dns
kubectl delete namespace external-dns
```

The records stay in the zone and keep working. If you want them gone, set `policy: sync` first, delete the Ingresses and
Services or their annotations, and uninstall after the run that removes the records. If you want to keep them, you can
delete the TXT records that begin with `heritage=external-dns` in the KAS panel.

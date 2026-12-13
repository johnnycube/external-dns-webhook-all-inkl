---
title: Monitor, update and remove external-dns
linkTitle: Operations
weight: 110
description: What the logs, probes and metrics of external-dns with the all-inkl.com webhook tell you, when a restart is safe, and how to update or remove both.
---

external-dns-webhook-all-inkl keeps nothing on disk. All state is in the zone, so you can delete the
pod or install everything again. Only not while the webhook writes.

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

The webhook 0.1.0 has no metrics. external-dns counts the calls it makes to the webhook, on port 7979 under `/metrics`:

| Metric | Watch for |
|---|---|
| `external_dns_controller_last_sync_timestamp_seconds` | the time of the last complete run. Alert when it is older than a few intervals |
| `external_dns_controller_consecutive_soft_errors` | failed runs in a row, 0 when all is well |
| `external_dns_webhook_provider_records_errors_total` | the zone could not be read |
| `external_dns_webhook_provider_applychanges_errors_total` | a change set failed at least in part. Alert on every increase, since [a record may be without an owner](/docs/ownership#when-an-ownership-record-is-missing) |
| `external_dns_registry_skipped_records_owner_mismatch_per_sync` | names that the cluster wants with a type that external-dns may not add, because it does not own the name |

For the Prometheus Operator, the chart has `serviceMonitor.enabled`. It also creates a target for the webhook at
`:8080/metrics`, which this version answers with 404. That target stays down; ignore it in your alerts.

## Restart

`helm upgrade`, a new Secret or a drained node restart the pod. The webhook waits ten seconds for a change set that is
running and is then gone, with the rest of the list unwritten. Look at the log first, and restart when the last `applied`
line is a while old.

Run one pod at a time. The chart allows no second replica and uses the strategy `Recreate`.

## Update

Read the [release notes](https://github.com/johnnycube/external-dns-webhook-all-inkl/releases), change
`provider.webhook.image.tag`, and run `helm upgrade`. Use a tag with a version: `main` is a build of unreleased code, and
`latest` can change under you. The version that runs is in the first line of the log.

external-dns and its chart have versions of their own. These docs were tested with external-dns 0.24.0 and the chart
1.24.0. Read its notes before an update; 0.22, for example,
[renamed the annotations](/docs/sources#the-annotation-prefix).

With a new version of either one, set `DRY_RUN` to `"true"` once more and compare. A run that wants to change nothing is
the sign that all is well.

## Remove it

```sh
helm -n external-dns uninstall external-dns
kubectl delete namespace external-dns
```

The records stay in the zone and keep working. If you want them gone, set `policy: sync` first, delete the Ingresses and
Services or their annotations, and uninstall after the run that removes the records. If you want to keep them, you can
delete the TXT records that begin with `heritage=external-dns` in the KAS panel.

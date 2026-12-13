---
title: Sync interval and KAS flood protection
linkTitle: Sync interval
weight: 80
description: How many KAS calls a run of external-dns makes, which interval and timeouts fit the flood protection of all-inkl.com, and what to do with many names.
---

Every answer of the KAS API names a pause, and the next call has to wait for it. external-dns-webhook-all-inkl keeps this
pause, so a run of external-dns takes as long as its calls have to wait. Five minutes are a good interval to begin with. How long the pause is, KAS decides with every answer;
[flood protection](https://allinkl.johanneskueber.com/kasapi/docs/flood-protection/) describes it in detail.

## What a run costs

| Event | KAS calls |
|---|---|
| Start, or no call for about half an hour | one login |
| Start, then once per `ZONE_CACHE_TTL` (one hour) | one list of the domains |
| Every run | one per zone, to read it |
| A run with changes | one more per zone that changes, and one per record created, changed or deleted |

A new name is two records, its own and the [ownership record](/docs/ownership), so two calls. A narrow
[`DOMAIN_FILTER`](/docs/what-it-changes#the-domain-filter) saves a call per run for every zone it leaves out.

## Changes sooner than every five minutes

external-dns can also start a run when an object in the cluster changes. Keep the interval, and set a minimum distance
between two runs:

```yaml {filename="values.yaml"}
interval: 5m
triggerLoopOnEvent: true

extraArgs:
  min-event-sync-interval: 30s
```

In a test with these values, the record of a new Ingress was written ten seconds after the Ingress. Without the third
setting the minimum is five seconds, and a rollout that touches many objects reads the zones each time.

## The three timeouts

external-dns gives up on the webhook after the sum of its read and write timeout. By default that is 15 seconds. It then
does not try again but exits, and Kubernetes restarts the container:

```text
level=fatal msg="failed to do run once: Get \"http://localhost:8888/records\": context deadline exceeded (Client.Timeout exceeded while awaiting headers)"
```

The webhook has a limit of its own, `REQUEST_TIMEOUT`, five minutes by default. It counts separately for reading the
records and for a change set. Keep the sum of the external-dns timeouts above it, so that the webhook stops first and can
report what is missing. The values of the [installation](/docs/getting-started#write-valuesyaml) have six minutes against
five.

## The first run with many names

A change set that does not finish within `REQUEST_TIMEOUT` is cut off. What is missing then is the end of the list, and
there stand the ownership records. external-dns
[does not write them later](/docs/ownership#when-an-ownership-record-is-missing), so plan the first run.

Two calls per name add up. If KAS asks for a pause of two seconds, five minutes are enough for about 70 new names. For
more, raise all three values for the first run:

```yaml {filename="values.yaml"}
provider:
  webhook:
    env:
      # … the entries you have …
      - name: REQUEST_TIMEOUT
        value: 30m

extraArgs:
  webhook-provider-read-timeout: 1m
  webhook-provider-write-timeout: 30m
```

Do not restart the pod while the webhook writes. You can also start with a part of the objects, with
[`labelFilter`](/docs/sources#choose-which-objects-count), and widen it step by step.

## Other programs on the same account

The webhook knows only its own calls. If the cert-manager webhook, Terraform or kascli uses the same KAS login at the
same moment, KAS answers one of them with `flood_protection`. The webhook repeats such a call up to three times, after
two, four and six seconds. If KAS still refuses, the call fails. A failed reading is repeated in the next run; a failed
change can leave a record [without an owner](/docs/ownership#when-an-ownership-record-is-missing).

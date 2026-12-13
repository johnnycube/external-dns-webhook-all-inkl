# Architecture

The webhook is one process in the external-dns pod. external-dns calls it over
HTTP on loopback; it calls the KAS SOAP API through kasapi.

```
external-dns ──HTTP :8888──▶ webhook ──SOAP/HTTPS──▶ kasapi.kasserver.com
kubelet ─────HTTP :8080──▶ /healthz, /readyz
Prometheus ──HTTP :8080──▶ /metrics
```

## Packages

- **`main`** — reads the environment (`config.go`), builds the kasapi client
  and the provider, and serves two listeners: the webhook protocol through
  the handlers of `sigs.k8s.io/external-dns/provider/webhook/api`, and the
  health probes plus `/metrics`. SIGTERM shuts both down gracefully.
  `KAS_API_ENDPOINT` and `KAS_AUTH_ENDPOINT` point kasapi at a fake server in
  tests; they are not a supported setting.
- **`internal/kasprovider`** — the `provider.Provider` implementation.
  `records.go` converts between KAS records and external-dns targets;
  `provider.go` holds the zone cache, `Records`, `AdjustEndpoints` and
  `ApplyChanges`; `metrics.go` the Prometheus collectors, which wrap every
  KAS call. `live_test.go`, behind the `live` build tag, is the round-trip
  test against a real zone.

## Data flow

`Records` lists the KAS domains in scope (cached for `ZONE_CACHE_TTL`), reads
each zone with `get_dns_settings`, drops read-only and unsupported records,
and groups the rest by name and type into endpoints in canonical form. A zone
that cannot be read fails the whole call — external-dns then skips the sync
instead of planning against a view with that zone's records missing.

`AdjustEndpoints` brings desired endpoints into the same canonical form and
drops TTLs and provider-specific settings, which KAS cannot store. Both sides
of the external-dns plan therefore compare equal once a change is applied.

`ApplyChanges` groups the change set into rrsets (zone, name, type) with the
targets to remove and the targets that must exist, reads every affected zone
once, and plans calls against that state. Targets that cannot be written —
one that does not parse, a TXT value over 255 characters, a name outside the
domain filter — become errors before any call:

1. records to drop and values to add are paired into `update_dns_settings`;
2. the remaining stale records are deleted;
3. the remaining values are added.

Deletions run before additions so a name can switch type, for example from A
to CNAME. Within each step the ownership records of the TXT registry go last
when deleting and first when adding, and one half of a record and its ownership
record is skipped when the other failed, so no record is left without an owner.
The registry marks them with the label `ownedRecord`. Errors are collected; the
rest of the change set still runs.

## Constraints

- **Flood protection.** kasapi serializes calls and waits out every
  `KasFloodDelay`. The design keeps the number of calls low rather than
  parallelizing them, which KAS would refuse.
- **No context from the framework.** The upstream handlers call the provider
  with `context.Background()`; the provider applies `REQUEST_TIMEOUT` itself.
- **Zones.** KAS has one zone per registered domain. Names under a subdomain
  are dotted record names in the parent zone.

# Architecture

The webhook is one process in the external-dns pod. external-dns calls it over
HTTP on loopback; it calls the KAS SOAP API through kasapi.

```
external-dns ──HTTP :8888──▶ webhook ──SOAP/HTTPS──▶ kasapi.kasserver.com
kubelet ─────HTTP :8080──▶ /healthz, /readyz
```

## Packages

- **`main`** — reads the environment (`config.go`), builds the kasapi client
  and the provider, and serves two listeners: the webhook protocol through
  the handlers of `sigs.k8s.io/external-dns/provider/webhook/api`, and the
  health probes. SIGTERM shuts both down gracefully.
- **`internal/kasprovider`** — the `provider.Provider` implementation.
  `records.go` converts between KAS records and external-dns targets;
  `provider.go` holds the zone cache, `Records`, `AdjustEndpoints` and
  `ApplyChanges`.

## Data flow

`Records` lists the KAS domains in scope (cached for `ZONE_CACHE_TTL`), reads
each zone with `get_dns_settings`, drops read-only and unsupported records,
and groups the rest by name and type into endpoints in canonical form.

`AdjustEndpoints` brings desired endpoints into the same canonical form and
drops TTLs and provider-specific settings, which KAS cannot store. Both sides
of the external-dns plan therefore compare equal once a change is applied.

`ApplyChanges` groups the change set into rrsets (zone, name, type) with the
targets to remove and the targets that must exist, reads every affected zone
once, and plans calls against that state:

1. records to drop and values to add are paired into `update_dns_settings`;
2. the remaining stale records are deleted;
3. the remaining values are added.

Deletions run before additions so a name can switch type, for example from A
to CNAME. Errors are collected; the rest of the change set still runs.

## Constraints

- **Flood protection.** kasapi serializes calls and waits out every
  `KasFloodDelay`. The design keeps the number of calls low rather than
  parallelizing them, which KAS would refuse.
- **No context from the framework.** The upstream handlers call the provider
  with `context.Background()`; the provider applies `REQUEST_TIMEOUT` itself.
- **Zones.** KAS has one zone per registered domain. Names under a subdomain
  are dotted record names in the parent zone.

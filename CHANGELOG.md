# Changelog

All notable changes to this project are documented here.
Format: Keep a Changelog. Versioning: Semantic Versioning.

## [Unreleased]

## [0.1.1] - 2026-12-15

### Changed

- **Breaking:** `DOMAIN_FILTER` is required. The webhook refuses to start
  without it instead of managing every domain of the KAS account.
- Image tags: a release `vX.Y.Z` publishes `vX.Y.Z`, `vX.Y`, `vX` and
  `latest`. Builds from `main` get only `sha-<short>`, so `latest` is the
  newest release rather than the newest commit.
- `ApplyChanges` refuses names outside `DOMAIN_FILTER` and
  `EXCLUDE_DOMAIN_FILTER`. Until now only reading was filtered, and a request
  could change any record in a zone the filter touches.
- A record whose ownership record is refused or fails is not written. Until now
  it was, and external-dns never updated or deleted it again. This concerns the
  domain itself when external-dns runs without a `txtPrefix`: instead of one
  record without an owner there is an error at every sync.
- `deploy/external-dns-values.yaml` sets `txtPrefix`, so the domain itself can
  be managed, and `managedRecordTypes`, so external-dns writes no CNAME beside
  your own MX, SRV, TXT or NS records. Names with such records get no A or AAAA
  record from external-dns either. Do not take over `txtPrefix` for an
  external-dns that already manages records.

### Fixed

- The container did not start with the official chart and
  `deploy/external-dns-values.yaml` ("image has non-numeric user"). The image
  names its user by number, and the values set `runAsUser` and `runAsGroup`,
  which helps images up to v0.1.0 too.
- A change set that was cut off, or a single failed call, left records without
  their ownership record. Ownership records are now created first and deleted
  last, and stay when their record could not be deleted.

### Added

- `/metrics` on `HEALTH_ADDRESS`: KAS calls by action and result, KAS call
  duration including the flood-protection wait, `Records` and `ApplyChanges`
  results, build info, Go runtime and process metrics. All webhook metrics
  carry the `allinkl_webhook_` prefix.
- A TXT value longer than 255 characters is rejected with an error instead of
  written. The record keeps its old value.
- `make test-live`: a round-trip test against a real KAS zone that writes,
  reads back and deletes one record per supported form.
- A GitHub Release for each version tag, with notes from this file and the
  cosign verify command.

## [0.1.0] - 2026-11-29

### Added

- external-dns webhook provider for all-inkl.com zones over the KAS API:
  negotiation, `GET`/`POST /records` and `/adjustendpoints`, with health
  probes on a separate port.
- A, AAAA, CNAME, MX, NS, SRV and TXT records; read-only KAS records are
  skipped.
- Change sets read each zone once and pair removals with additions into
  `update_dns_settings` calls.
- Domain filter and exclusions, zone-list cache, dry run, request timeout.
- Example values for the official external-dns chart.

# Changelog

All notable changes to this project are documented here.
Format: Keep a Changelog. Versioning: Semantic Versioning.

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

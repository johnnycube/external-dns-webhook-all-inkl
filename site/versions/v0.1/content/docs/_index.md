---
title: external-dns-webhook-all-inkl documentation
linkTitle: Docs
description: Install the all-inkl.com webhook for external-dns, choose what it may change, take over existing DNS records, and look up settings and error messages.
weight: 1
sidebar:
  open: true
---

This is the documentation of external-dns-webhook-all-inkl {{< version >}}, a webhook provider with which external-dns
manages DNS records at all-inkl.com. It was written with external-dns 0.24.0 and its Helm chart 1.24.0. Start with the
[installation](/docs/getting-started), which begins as a dry run, and read
[what external-dns can change in a zone](/docs/what-it-changes) before you switch that off.

| You want to | Read |
|---|---|
| install it with the Helm chart of external-dns | [Install with Helm](/docs/getting-started) |
| install it without Helm | [Plain manifests](/docs/manifests) |
| get a record from a Service, an Ingress or an HTTPRoute | [Services, Ingresses and Gateway API](/docs/sources) |
| write MX, SRV or TXT records | [Record types](/docs/record-types) |
| know what it deletes, and prevent that | [What it can change](/docs/what-it-changes) |
| understand the TXT records it adds | [Ownership](/docs/ownership) |
| use it on a zone that has records already | [Existing records](/docs/existing-records) |
| choose an interval and timeouts | [Sync interval](/docs/sync-interval) |
| protect the KAS password, verify the image | [Credentials and security](/docs/security) |
| look up a setting or an endpoint | [Configuration](/docs/configuration) |
| monitor, update or remove it | [Operations](/docs/operations) |
| understand an error message | [Troubleshooting](/docs/troubleshooting) |

KAS is the customer panel of all-inkl.com, and the KAS API is its SOAP interface. The project is unofficial.

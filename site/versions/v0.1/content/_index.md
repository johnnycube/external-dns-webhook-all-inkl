---
title: external-dns webhook
statement: A webhook provider that lets external-dns manage DNS zones at all-inkl.com
lead: >-
  external-dns reads host names from the Services, Ingresses and Gateway routes of a Kubernetes cluster. This webhook
  runs beside it in the same pod and writes them as records into your zones, through the KAS API.
actions:
  - { text: Install with Helm, link: /docs/getting-started }
  - { text: What it can delete, link: /docs/what-it-changes }
record: web
---

## Not yet run against a live account

The webhook is tested with external-dns 0.24 against a fake of the KAS API. Nobody has run it against a live all-inkl
account yet. Begin with `DRY_RUN`, then with a zone that nothing depends on.

## What it does to a zone

An Ingress for `app.example.org` and a Service for `shop.example.org` become these records:

```text
NAME              TYPE    DATA
edns-a.app        TXT     heritage=external-dns,external-dns/owner=my-cluster,external-dns/resource=ingress/default/app
app               A       192.0.2.80
edns-cname.shop   TXT     heritage=external-dns,external-dns/owner=my-cluster,external-dns/resource=service/default/shop
shop              CNAME   example.org.
```

The TXT records say [who owns a name](/docs/ownership). external-dns changes and deletes no record without one. You can
[hand such a record over](/docs/existing-records) later.

A target that is a host name, like the one in the example above, becomes a CNAME, and a CNAME must be alone at its name.
Never use such a target for the domain itself or for a name with MX or TXT records: external-dns can put the CNAME
[beside them](/docs/what-it-changes#a-cname-beside-mx-and-txt-records), and then mail may stop arriving.

## Install

The official external-dns chart runs the webhook as a sidecar. [Install with Helm](/docs/getting-started) has the complete
`values.yaml`. It starts as a dry run, with the webhook's own `DRY_RUN`. The `--dry-run` flag of external-dns
[does not stop the webhook](/docs/what-it-changes#dry-run) from writing.

```sh
kubectl create namespace external-dns
kubectl -n external-dns create secret generic allinkl-kas \
  --from-literal=login='w0123456' --from-literal=password='<KAS_PASSWORD>'
helm upgrade --install external-dns external-dns --version 1.24.0 \
  --repo https://kubernetes-sigs.github.io/external-dns/ \
  -n external-dns -f values.yaml
```

There are [plain manifests](/docs/manifests) as well.

## What it does not do

- It sets no TTL. [KAS has none per record](/docs/record-types#why-there-is-no-ttl).
- It writes no CAA record. Those of a zone stay untouched.
- It does not log in with two-factor authentication.
- It is no tool for certificates. The [cert-manager webhook](https://allinkl.johanneskueber.com/cert-manager/) answers
  the DNS-01 challenge and runs beside this one.
- It needs a cluster. Without one, take the [Terraform provider](https://allinkl.johanneskueber.com/terraform/) or
  [kascli](https://allinkl.johanneskueber.com/kasapi/).

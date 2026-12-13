---
title: Install external-dns for all-inkl.com with Helm
linkTitle: Install with Helm
weight: 10
description: Run external-dns with the all-inkl.com webhook as a sidecar. The Secret, a complete values.yaml for the official chart, a dry run, then the first DNS record.
---

The Helm chart of external-dns runs external-dns-webhook-all-inkl as a second container in the external-dns pod. You
give it a KAS login and a domain. The values below begin as a dry run: the webhook logs what it would write.

You need a Kubernetes cluster, Helm, and a domain whose DNS zone is at all-inkl.com. The KAS login must not use two-factor
authentication, because the webhook cannot enter a PIN. The chart below brings external-dns 0.24.0. With another chart,
use external-dns [0.18 or newer](/docs/operations#update).

If external-dns runs in the cluster already and you only update the webhook, read
[Update from 0.1.0](/docs/operations#update-from-010) first.

## Store the KAS login

```sh
kubectl create namespace external-dns
kubectl -n external-dns create secret generic allinkl-kas \
  --from-literal=login='w0123456' \
  --from-literal=password='<KAS_PASSWORD>'
```

## Write values.yaml

Replace `example.org` in both places and choose a name for `txtOwnerId`.

```yaml {filename="values.yaml"}
provider:
  name: webhook
  webhook:
    image:
      repository: ghcr.io/johnnycube/external-dns-webhook-all-inkl
      tag: v{{< version >}}
    env:
      - name: KAS_LOGIN
        valueFrom:
          secretKeyRef:
            name: allinkl-kas
            key: login
      - name: KAS_PASSWORD
        valueFrom:
          secretKeyRef:
            name: allinkl-kas
            key: password
      - name: DOMAIN_FILTER
        value: example.org
      - name: DRY_RUN
        value: "true"

domainFilters:
  - example.org

sources:
  - service
  - ingress

managedRecordTypes: [A, AAAA, CNAME, MX, SRV, TXT, NS]
policy: upsert-only
registry: txt
txtOwnerId: my-cluster
txtPrefix: "edns-%{record_type}."
interval: 5m

extraArgs:
  webhook-provider-read-timeout: 1m
  webhook-provider-write-timeout: 5m
```

| Value | Why |
|---|---|
| `DOMAIN_FILTER` | Required. The webhook [refuses a change](/docs/what-it-changes#the-domain-filter) to any name outside it. |
| `DRY_RUN` | The webhook logs its changes and makes none. Only this variable does that. With `--dry-run` of external-dns, the records [are written](/docs/what-it-changes#dry-run). |
| `managedRecordTypes` | external-dns sees your MX, SRV, TXT and NS records, and [puts no CNAME beside them](/docs/what-it-changes#a-cname-beside-mx-and-txt-records). |
| `policy: upsert-only` | external-dns deletes no name, but it removes extra values of a name it owns. See [policies](/docs/what-it-changes#policies). |
| `txtOwnerId` | The name under which external-dns marks its records. Give every cluster its own, and do not change it later. |
| `txtPrefix` | Puts the [mark of `example.org` itself](/docs/ownership#records-for-the-domain-itself) into your zone. For a new installation only: [do not add it](#if-external-dns-has-written-to-the-zone-before) to one that has written records. |
| `interval`, `extraArgs` | The KAS API demands a pause after every call. The defaults of external-dns, one minute and 15 seconds, are [too short for it](/docs/sync-interval). |

## Install the chart

```sh
helm upgrade --install external-dns external-dns --version 1.24.0 \
  --repo https://kubernetes-sigs.github.io/external-dns/ \
  -n external-dns -f values.yaml
```

```console
$ kubectl -n external-dns rollout status deploy/external-dns
deployment "external-dns" successfully rolled out
$ kubectl -n external-dns logs deploy/external-dns -c webhook
time=2026-12-13T00:27:24.630Z level=INFO msg=started version=v{{< version >}} webhook=127.0.0.1:8888 health=[::]:8080 domainFilter=[example.org] dryRun=true
```

The last line has to say `dryRun=true`. If the cluster already has Ingresses or Services with host names in the
domain, their records follow in the log.

## Look at a dry run

This Service needs no load balancer and no pods. It asks for one CNAME record:

```yaml {filename="dns-test.yaml"}
apiVersion: v1
kind: Service
metadata:
  name: dns-test
  annotations:
    external-dns.kubernetes.io/hostname: dns-test.example.org
spec:
  type: ExternalName
  externalName: example.org
```

external-dns looks every five minutes, and once when it starts. Apply the file and restart it:

```console
$ kubectl apply -f dns-test.yaml
service/dns-test created
$ kubectl -n external-dns rollout restart deploy/external-dns
deployment.apps/external-dns restarted
$ kubectl -n external-dns rollout status deploy/external-dns
deployment "external-dns" successfully rolled out
$ kubectl -n external-dns logs deploy/external-dns -c webhook
time=2026-12-13T00:27:25.638Z level=INFO msg="dry run: skipping KAS call" action=create zone=example.org name=edns-cname.dns-test type=TXT data="heritage=external-dns,external-dns/owner=my-cluster,external-dns/resource=service/default/dns-test" id=""
time=2026-12-13T00:27:25.638Z level=INFO msg="dry run: skipping KAS call" action=create zone=example.org name=dns-test type=CNAME data=example.org. id=""
```

The second line is the record, the first one its [ownership record](/docs/ownership). Read the whole list. Everything in
it will happen as soon as the dry run ends.

## If external-dns has written to the zone before

Keep the `txtPrefix` and the `txtOwnerId` it had, and leave `txtPrefix` out if it had none. external-dns finds its
ownership records by the prefix. With another one, all records it has made
[are no longer its own](/docs/ownership#records-for-the-domain-itself), and it stops updating them.

## Check the targets first

Look for `type=CNAME` in the list. Never let a host name be the target of the domain itself or of a name that has MX or
TXT records. DNS allows no other record beside a CNAME, and mail to that name may stop arriving. `managedRecordTypes` in
the values prevents most of these cases, [but not all](/docs/what-it-changes#a-cname-beside-mx-and-txt-records).

## Write the first record

Set `DRY_RUN` to `"false"` in `values.yaml`, and run the same `helm upgrade` again. Wait for the new pod before you look at
the log:

```console
$ kubectl -n external-dns rollout status deploy/external-dns
deployment "external-dns" successfully rolled out
$ kubectl -n external-dns logs deploy/external-dns -c webhook
time=2026-12-13T00:27:59.246Z level=INFO msg=started version=v{{< version >}} webhook=127.0.0.1:8888 health=[::]:8080 domainFilter=[example.org] dryRun=false
time=2026-12-13T00:28:01.342Z level=INFO msg=applied action=create zone=example.org name=edns-cname.dns-test type=TXT data="heritage=external-dns,external-dns/owner=my-cluster,external-dns/resource=service/default/dns-test" id=""
time=2026-12-13T00:28:01.843Z level=INFO msg=applied action=create zone=example.org name=dns-test type=CNAME data=example.org. id=""
```

Both records are in the KAS panel now. From the next run on, external-dns logs `All records are already up to date`.

## Clean up

```sh
kubectl delete service dns-test
```

With `upsert-only` the two records stay in the zone. Delete `dns-test` and `edns-cname.dns-test` in the panel, or with
[kascli](https://allinkl.johanneskueber.com/kasapi/docs/dns-records/).

Then point a real [Service, Ingress or HTTPRoute](/docs/sources) at the domain. If the name exists in the zone already,
read [Existing records](/docs/existing-records) first.

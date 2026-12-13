---
title: Install external-dns for all-inkl.com with Helm
linkTitle: Install with Helm
weight: 10
description: Run external-dns with the all-inkl.com webhook as a sidecar. The Secret, a complete values.yaml for the official chart, a dry run, then the first DNS record.
---

The Helm chart of external-dns runs external-dns-webhook-all-inkl as a second container in the external-dns pod. You
give it a KAS login and a domain. The values below begin as a dry run: the webhook logs what it would write.

You need a Kubernetes cluster, Helm, and a domain whose DNS zone is at all-inkl.com. The KAS login must not use two-factor
authentication, because the webhook cannot enter a PIN.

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
      tag: v0.1.0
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
    securityContext:
      runAsUser: 65532
      runAsGroup: 65532

domainFilters:
  - example.org

sources:
  - service
  - ingress

managedRecordTypes: [A, AAAA, CNAME, MX, SRV, TXT, NS]
policy: upsert-only
registry: txt
txtOwnerId: my-cluster
interval: 5m

extraArgs:
  webhook-provider-read-timeout: 1m
  webhook-provider-write-timeout: 5m
```

| Value | Why |
|---|---|
| `securityContext` | The chart demands a user that is not root, and the image names its user `nonroot` without a number. Without `runAsUser` the container [does not start](/docs/troubleshooting#container-has-runasnonroot-and-image-has-non-numeric-user). The example file in the repository at v0.1.0 lacks it. |
| `DOMAIN_FILTER` | Without it, the webhook offers external-dns every domain of the KAS login. |
| `DRY_RUN` | The webhook logs its changes and makes none. Only this variable does that. With `--dry-run` of external-dns, the records [are written](/docs/what-it-changes#dry-run). |
| `managedRecordTypes` | external-dns sees your MX, SRV, TXT and NS records, and [puts no CNAME beside them](/docs/what-it-changes#a-cname-beside-mx-and-txt-records). |
| `policy: upsert-only` | external-dns deletes no name, but it removes extra values of a name it owns. See [policies](/docs/what-it-changes#policies). |
| `txtOwnerId` | The name under which external-dns marks its records. Give every cluster its own, and do not change it later. |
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
time=2026-12-13T00:27:24.630Z level=INFO msg=started version=v0.1.0 webhook=127.0.0.1:8888 health=[::]:8080 domainFilter=[example.org] dryRun=true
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
time=2026-12-13T00:27:25.638Z level=INFO msg="dry run: skipping KAS call" action=create zone=example.org name=dns-test type=CNAME data=example.org. id=""
time=2026-12-13T00:27:25.638Z level=INFO msg="dry run: skipping KAS call" action=create zone=example.org name=cname-dns-test type=TXT data="heritage=external-dns,external-dns/owner=my-cluster,external-dns/resource=service/default/dns-test" id=""
```

The first line is the record, the second one its [ownership record](/docs/ownership). Read the whole list. Everything in
it will happen as soon as the dry run ends.

## Decide about the apex first

If external-dns is to write a record for `example.org` itself or for `*.example.org`, set `txtPrefix`
[as described there](/docs/ownership#records-for-the-domain-itself) now. A later change of the prefix makes external-dns
forget which records are its own.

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
time=2026-12-13T00:27:59.246Z level=INFO msg=started version=v0.1.0 webhook=127.0.0.1:8888 health=[::]:8080 domainFilter=[example.org] dryRun=false
time=2026-12-13T00:28:01.342Z level=INFO msg=applied action=create zone=example.org name=dns-test type=CNAME data=example.org. id=""
time=2026-12-13T00:28:01.843Z level=INFO msg=applied action=create zone=example.org name=cname-dns-test type=TXT data="heritage=external-dns,external-dns/owner=my-cluster,external-dns/resource=service/default/dns-test" id=""
```

Both records are in the KAS panel now. From the next run on, external-dns logs `All records are already up to date`.

## Clean up

```sh
kubectl delete service dns-test
```

With `upsert-only` the two records stay in the zone. Delete `dns-test` and `cname-dns-test` in the panel, or with
[kascli](https://allinkl.johanneskueber.com/kasapi/docs/dns-records/).

Then point a real [Service, Ingress or HTTPRoute](/docs/sources) at the domain. If the name exists in the zone already,
read [Existing records](/docs/existing-records) first.

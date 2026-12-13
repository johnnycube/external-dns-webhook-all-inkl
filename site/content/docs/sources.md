---
title: DNS records from Services, Ingresses and routes
linkTitle: Services, Ingresses, Gateway API
weight: 30
description: The annotations and hosts from which external-dns makes records at all-inkl.com, for LoadBalancer Services, Ingresses and HTTPRoutes, with working examples.
---

external-dns finds the host names, and external-dns-webhook-all-inkl writes them into the zone. Which kinds of objects
external-dns reads is its setting `sources`. Each host name becomes an A record for an IPv4 address, an AAAA record for
an IPv6 address, or a CNAME for a host name.

## Service

A Service of the type `LoadBalancer` needs the annotation `hostname`. The address comes from the load balancer:

```yaml
apiVersion: v1
kind: Service
metadata:
  name: website
  annotations:
    external-dns.kubernetes.io/hostname: www.example.org
spec:
  type: LoadBalancer
  selector: { app: website }
  ports: [{ port: 443 }]
```

The annotation `target` replaces what the load balancer reports. Use it when the cluster is behind a router or a proxy
and the load balancer has a private address:

```yaml
    external-dns.kubernetes.io/target: 192.0.2.80
```

A host name as `target` gives a CNAME, several values are separated by commas. Never use a host name for the domain itself or
for a name that has [MX or TXT records](/docs/what-it-changes#a-cname-beside-mx-and-txt-records). Some load balancers report
a host name instead of an address; the same applies to them.

## Ingress

An Ingress needs no annotation. external-dns takes the hosts from its rules and its `tls` list, and the
address from its status:

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: app
spec:
  rules:
    - host: app.example.org
      http:
        paths:
          - path: /
            pathType: Prefix
            backend: { service: { name: app, port: { number: 80 } } }
```

That also means that every Ingress in the cluster with a host in your domain gets a record. The annotation `target`
works here too.

## Gateway API

Add the source for the kind of route:

```yaml {filename="values.yaml"}
sources:
  - service
  - ingress
  - gateway-httproute
```

external-dns takes the hosts of the route, and the address from the status of the Gateway that accepts it:

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: docs
spec:
  parentRefs: [{ name: public }]
  hostnames: [docs.example.org]
  rules:
    - backendRefs: [{ name: docs, port: 80 }]
```

Here the annotation `target` belongs on the Gateway, not on the route. external-dns describes
[the placement](https://kubernetes-sigs.github.io/external-dns/latest/docs/annotations/annotations/#gateway-api-annotation-placement)
and [the other sources](https://kubernetes-sigs.github.io/external-dns/latest/docs/sources/about/).

## The annotation prefix

external-dns 0.22 renamed its annotations from `external-dns.alpha.kubernetes.io/` to `external-dns.kubernetes.io/`.
Since then it ignores the old name without a message. If you have objects with the old one, let it read both:

```yaml {filename="values.yaml"}
extraArgs:
  enable-legacy-annotation-prefix: true
```

`extraArgs` is one map, so add the line to the timeouts that are there already.

## Choose which objects count

`annotationFilter` and `labelFilter` in the values of the chart limit external-dns to some objects. With this one it
ignores whatever does not carry the label:

```yaml {filename="values.yaml"}
labelFilter: dns=public
```

The label has to be on the Service, the Ingress or the route itself.

## Subdomains

KAS has no zones for subdomains. `app.lan.example.org` becomes the record `app.lan` in the zone `example.org`. The
webhook finds the zone by itself, also when the [domain filter](/docs/what-it-changes#the-domain-filter) is
`lan.example.org`.

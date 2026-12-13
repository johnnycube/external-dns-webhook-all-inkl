---
title: external-dns for all-inkl.com without Helm
linkTitle: Plain manifests
weight: 20
description: ServiceAccount, RBAC and a Deployment with external-dns and the all-inkl.com webhook as two containers of one pod, for clusters without Helm or with GitOps.
---

Without Helm, external-dns-webhook-all-inkl needs one Deployment with two containers: external-dns, and the webhook that
it calls on `localhost:8888`. The manifest below watches Services and Ingresses, meets the Pod Security Standard
`restricted`, and starts as a dry run.

Create the namespace and the Secret `allinkl-kas` as in [Install with Helm](/docs/getting-started#store-the-kas-login),
replace `example.org` in both places, then run `kubectl apply -f external-dns.yaml`.

`DRY_RUN` in the manifest is what makes it a dry run. Do not use the flag `--dry-run` of external-dns instead: the webhook
[writes the records all the same](/docs/what-it-changes#dry-run).

```yaml {filename="external-dns.yaml"}
apiVersion: v1
kind: ServiceAccount
metadata:
  name: external-dns
  namespace: external-dns
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: external-dns
rules:
  - apiGroups: [""]
    resources: [nodes]
    verbs: [list, watch]
  - apiGroups: [""]
    resources: [pods, services]
    verbs: [get, list, watch]
  - apiGroups: [discovery.k8s.io]
    resources: [endpointslices]
    verbs: [get, list, watch]
  - apiGroups: [networking.k8s.io]
    resources: [ingresses]
    verbs: [get, list, watch]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: external-dns
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: external-dns
subjects:
  - kind: ServiceAccount
    name: external-dns
    namespace: external-dns
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: external-dns
  namespace: external-dns
spec:
  replicas: 1
  strategy:
    type: Recreate
  selector:
    matchLabels:
      app: external-dns
  template:
    metadata:
      labels:
        app: external-dns
    spec:
      serviceAccountName: external-dns
      securityContext:
        runAsNonRoot: true
        runAsUser: 65532
        runAsGroup: 65532
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: external-dns
          image: registry.k8s.io/external-dns/external-dns:v0.24.0
          args:
            - --provider=webhook
            - --source=service
            - --source=ingress
            - --domain-filter=example.org
            - --managed-record-types=A
            - --managed-record-types=AAAA
            - --managed-record-types=CNAME
            - --managed-record-types=MX
            - --managed-record-types=SRV
            - --managed-record-types=TXT
            - --managed-record-types=NS
            - --policy=upsert-only
            - --registry=txt
            - --txt-owner-id=my-cluster
            - --txt-prefix=edns-%{record_type}.
            - --interval=5m
            - --webhook-provider-read-timeout=1m
            - --webhook-provider-write-timeout=5m
          ports:
            - name: http
              containerPort: 7979
          livenessProbe:
            httpGet:
              path: /healthz
              port: http
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop: [ALL]
        - name: webhook
          image: ghcr.io/johnnycube/external-dns-webhook-all-inkl:v{{< version >}}
          env:
            - name: KAS_LOGIN
              valueFrom:
                secretKeyRef:
                  name: allinkl-kas
                  key: login
            - name: KAS_PASSWORD_FILE
              value: /etc/allinkl-kas/password
            - name: DOMAIN_FILTER
              value: example.org
            - name: DRY_RUN
              value: "true"
          ports:
            - name: http-webhook
              containerPort: 8080
          livenessProbe:
            httpGet:
              path: /healthz
              port: http-webhook
          readinessProbe:
            httpGet:
              path: /readyz
              port: http-webhook
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop: [ALL]
          volumeMounts:
            - name: allinkl-kas
              mountPath: /etc/allinkl-kas
              readOnly: true
      volumes:
        - name: allinkl-kas
          secret:
            secretName: allinkl-kas
            items:
              - key: password
                path: password
```

The password comes from a file here, so it does not stand in the environment of the container.

Keep `replicas: 1` and `Recreate`. external-dns has no leader election, and two of them would write the same records
twice.

For [Gateway API routes](/docs/sources#gateway-api) or [DNSEndpoint objects](/docs/record-types#mx-srv-txt-and-ns-records)
external-dns needs more rights than this ClusterRole has, and the CRD of `DNSEndpoint`. The chart adds both for
the sources you list. `helm template` with the [values of the chart](/docs/getting-started#write-valuesyaml) prints its manifests.

If external-dns has written to the zone before, [keep the prefix it
had](/docs/getting-started#if-external-dns-has-written-to-the-zone-before) instead of `--txt-prefix` above.

Continue with the [dry run](/docs/getting-started#look-at-a-dry-run).

---
name: Bug report
about: The webhook does not create, update or remove a record as expected
labels: bug
---

**Versions**: webhook image, external-dns (chart and image), Kubernetes

**What happened**: the external-dns and webhook log lines around the change
(`kubectl -n external-dns logs deploy/external-dns -c webhook`; remove
credentials)

**Expected**:

**Steps to reproduce**: the source object (Ingress, Service, DNSEndpoint …) and
the external-dns values (credentials removed)

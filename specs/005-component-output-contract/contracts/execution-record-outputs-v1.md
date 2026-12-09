# Contract: Atmos Pro execution record, `outputs` extension v1

Added to `data` with `proexec.VersionedData(1, "outputs", payload)`. No existing extension changes (FR-010a).

```json
{ "outputs": { "version": 1, "component": "app-image", "stack": "prod",
  "values": { "image": "registry/app:1.2", "digest": "sha256:..." } } }
```
On a read failure: `"error": "<text>"` replaces `values`. Sensitive values are masked before upload (FR-010). A payload over the size limit uses the existing out-of-band delivery. A Pact consumer test under `pkg/pro` (build tag `pact`) covers the shape.

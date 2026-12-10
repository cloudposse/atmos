# Contract: Atmos Pro execution record, `outputs` extension v1

Added to the record's `data` as the key `outputs`, next to any other extension of the same record. No existing extension changes (FR-010a). A command that reads no output adds nothing, so its record is the same as before.

A command can read several source components, so the extension holds one entry for each lookup in `reads`:

```json
{ "outputs": { "version": 1, "reads": [
  { "component": "app-image", "stack": "prod", "type": "container",
    "values": { "image": "registry/app:1.2", "digest": "sha256:..." } },
  { "component": "db", "stack": "prod", "error": "<text>" }
] } }
```

- `type` is the type of the source component. It is absent when the type could not be found.
- `values` holds every published key that has a value. A metadata key that the real system does not carry is left out.
- On a read failure, `error` replaces `values`. A failed read never stops the upload.
- A value that the source marks sensitive is replaced by the common mask placeholder. Every string, also inside maps and lists, and the error text, passes the secret masker (FR-010). The whole record is masked again before upload.
- One lookup for each source in a command gives one entry, as the command reuses the lookup (FR-008b).
- A payload over the size limit uses the existing out-of-band delivery. It is never cut (FR-010a).

The shape is covered by a Pact consumer test in `pkg/pro/consumer_pact_outputs_test.go` (build tag `pact`).

> Earlier drafts of this file showed one flat source with no `reads` list. It changed because a command can read more than one source.

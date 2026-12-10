# Contract: the `!stack.output` YAML function

**Form**: `!stack.output <component> [<stack>] <key>`

| Case | Result |
|------|--------|
| Source exists, key published | The value. |
| Key not published | Error. Names the key, the component and the published keys (FR-004). |
| Component has no output | Error. Names the component and the stack (FR-005). |
| Metadata key empty | Error. Says the real system does not carry it (FR-002b). |
| Lookup fails or exceeds 30 s | Error with the cause. No older value, no retry (FR-007b). |
| Any command that processes functions | Live read (FR-008a). |
| `--skip=stack.output` or `--process-functions=false` | The call text stays. No read (FR-008a). |
| Two types share the name | Error. Names both components and both types (FR-016). |

Side effects: none on ordering and none on dependencies (FR-009). One lookup for each source in one command (FR-008b).

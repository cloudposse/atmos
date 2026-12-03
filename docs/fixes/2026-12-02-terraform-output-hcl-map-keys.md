# Fix: `terraform output --format=hcl` writes valid HCL for any map key or string value

**Date:** 2026-12-02

## Summary

`atmos terraform output --format=hcl` could write a `.tfvars` file that Terraform cannot load. Map keys were written
verbatim, so a key such as `owner team` or `kubernetes.io/role` produced `owner team = "platform"`, which the HCL
parser rejects with "Missing key/value separator". String values were quoted with Go's `%q`, which is not HCL
escaping. Map keys that are not HCL identifiers are now quoted, and every string (values and quoted keys) is escaped
with HCL's own rules, so the exported file always parses. Without `--flatten` or `--uppercase` it evaluates back to
the original outputs, with two pre-existing exceptions: an all-output export skips outputs whose value is `null` (a
single named output is written as `name = null`), and numbers are decoded as 64-bit floats, so integers above 2^53
can lose precision. `--uppercase` renames outputs, and `--flatten` (all-output exports only) replaces nested values
with flattened top-level names; those with non-null values must be HCL identifiers or the command fails.
`--output-file` appends, so the round trip assumes a new or empty file.
[Issue #3808](https://github.com/cloudposse/atmos/issues/3808)

## Context

`formatHCLObject` in `pkg/output/format.go` wrote each map entry as `fmt.Sprintf("%s = %s", key, value)`, and
`valueToHCL` quoted strings with `fmt.Sprintf("%q", v)`. Parsing the output with `hclsyntax` and evaluating it the way
Terraform loads a `.tfvars` file (no variables, no functions) showed several failures on `main`:

| Input | Result on `main` |
| --- | --- |
| Map key `owner team` (the issue) | Parse error: "Missing key/value separator" |
| Map key `kubernetes.io/role` | Evaluated as a traversal: "Variables not allowed" |
| Map key `for` as the first key | Parse error: `{ for ...` starts a for expression |
| String value `prefix ${var.x}` | Evaluated as an interpolation: "Variables not allowed" |
| String value `a %{ if true }b%{ endif }` | Parsed, but silently became `a b` |
| String value containing a bell (`\a`) or NUL | Parse error: Go escapes such as `\a` and `\x00` are not valid HCL |

Keys that are valid identifiers (`name`, `my-key`) and plain strings were already correct. Top-level attribute names
are Terraform output names, which are always HCL identifiers, except with `--flatten`: flattening folds nested map keys
into the top-level name (`tags` + `owner team` -> `tags_owner team`), and HCL cannot quote top-level attribute names, so
such output can never parse.

## Changes

- New `pkg/output/format_hcl.go`, which now holds all HCL formatting (`formatHCL`, `formatSingleHCL`, `valueToHCL` and
  its helpers moved unchanged from `pkg/output/format.go`, keeping both files under the 600-line limit) plus:
  - `quoteHCLString` quotes a string with `hclwrite.TokensForValue(cty.StringVal(s))`, the HCL library's own writer:
    quotes, backslashes and control characters are escaped the HCL way, and the template introducers `${` and `%{`
    are written as `$${` and `%%{`. Non-ASCII text is kept as-is.
  - `hclObjectKey` writes a key bare when it is a valid HCL identifier and not one of `for`, `in`, `if`, `null`,
    `true`, `false`; any other key (spaces, slashes, a leading digit, an empty string, a keyword) is written as a
    quoted string. Quoting is always safe because a quoted object key is read as a literal string.
  - `validateHCLAttributeName` rejects a top-level name that is not an HCL identifier with the new sentinel
    `ErrHCLInvalidAttributeName` (in `errors/errors.go`), an explanation naming the attribute, and hints to omit
    `--flatten` or use `json`/`yaml`. `formatHCL` and `formatSingleHCL` call it before writing, so `--flatten` with a
    non-identifier nested key fails clearly instead of writing an invalid file. Null outputs are skipped before the
    check, as before.
  - `valueToHCL` uses `quoteHCLString` for strings, and `formatHCLObject` uses `hclObjectKey` for keys. Both the
    multi-output path and the single-output path (`atmos terraform output <component> <output> --format=hcl`) go
    through these functions.
- `website/docs/cli/commands/terraform/terraform-output.mdx`: documents that the `hcl` format quotes non-identifier
  map keys and escapes strings with HCL rules; that without `--flatten` or `--uppercase` the file loads back as the
  original outputs, except that an all-output export skips null outputs (a named null output is written as
  `name = null`) and integers above 2^53 can lose precision (numbers are decoded as 64-bit floats in every format); that
  `--uppercase` renames outputs and `--flatten` restructures them (`tags.name` becomes `tags_name`); and that
  `--flatten` applies only to all-output exports, where every flattened name with a non-null value must be an HCL
  identifier (otherwise the command fails); and that the round trip needs a new or empty file, because `--output-file`
  appends. The `--flatten` flag description says the same about flattened names.

Output for identifier keys and ordinary strings is byte-for-byte unchanged.

## Validation

- New `pkg/output/format_hcl_parse_test.go`:
  - `TestFormatHCL_RoundTripsThroughHCLParser`: parses the formatter output with `hclsyntax`, evaluates every
    attribute without variables or functions (as Terraform loads a `.tfvars` file), and compares the result to the
    original outputs. Cases: the issue reproduction (`owner team`, `kubernetes.io/role`), non-identifier keys (leading
    digit, dot, colon, quote, backslash, tab, empty key, non-ASCII, symbols, `${...}` and `%{...}` inside keys), HCL
    keyword keys including `for` as the only key, identifier keys, nested maps and lists of maps with unsafe keys,
    string values with `${`, `%{`, already-escaped `$${`/`%%{`, lone and trailing `$`/`%`, control characters (bell,
    vertical tab, form feed, NUL, DEL), CRLF, quotes, backslashes and Unicode, and scalars. Before the change every
    case with an unsafe key or string failed; after it, all pass.
  - `TestFormatSingleValueHCL_RoundTripsThroughHCLParser`: the same round trip for the single-output path.
  - `TestFormatHCL_IdentifierKeysUnchanged`: identifier keys keep the existing unquoted output exactly.
  - `TestHCLObjectKey` and `TestQuoteHCLString`: the key quoting and string escaping rules.
  - `TestFormatHCL_InvalidTopLevelNamesAreRejected`: `--flatten` with a nested `owner team` key fails with
    `ErrHCLInvalidAttributeName` naming `tags_owner team` (it wrote invalid HCL before), `--flatten` with identifier
    keys still writes parseable HCL, the same outputs without `--flatten` parse with the quoted nested key,
    `--uppercase` names stay valid, a null output with an invalid name is skipped rather than rejected, the
    single-output path rejects an invalid name, and a keyword such as `for` is accepted as a top-level name.
- `go test ./pkg/output/...` passes, including the existing HCL tests. Every function in `pkg/output/format_hcl.go`
  has 100% statement coverage.
- Manual, with Terraform v1.5.7: the formatter output for `tags = { "owner team" = "platform", "kubernetes.io/role" =
  "worker", Name = "app" }` and `banner = "use ${var.x} and %{ if x }y%{ endif }"` was written to `outputs.auto.tfvars`
  for a module with `map(string)` and `string` variables. With the formatter from `main`, `terraform plan` fails with
  "Missing key/value separator" on `owner team = "platform"`. With this change, `terraform plan` succeeds and reports
  the original keys and the literal `${var.x}` and `%{ if x }` text.
- No CLI acceptance test or golden snapshot covers `--format=hcl` output. The packages that import `pkg/output`
  (`pkg/terraform/output`, `pkg/component/aws/cloudformation`) and `cmd/terraform` pass.
- `go build ./...` succeeds and `atmos lint --changed` reports 0 issues.
- `cd website && pnpm install --frozen-lockfile && pnpm run build` succeeds, with no broken anchors on the
  `terraform output` page.

## Follow-ups

None.

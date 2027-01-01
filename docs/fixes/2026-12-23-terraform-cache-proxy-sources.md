# Fix: Terraform registry cache proxy serves only the module sources it issued

**Date:** 2026-12-23

## Summary

The Terraform registry cache proxy (`components.terraform.cache.enabled`) now serves only the module sources it issued
during the current run, fetches only remote module sources, and keeps Terraform's registry credentials on the registry
host. Cached files are readable by the owning user only.

## Context

For each Terraform run, the cache starts a local HTTPS proxy on `127.0.0.1` and points Terraform at it. A module
download resolution is rewritten to a `/modules/_source/<encoded source>.tar.gz` URL on the proxy, which resolves the
source with go-getter and caches the tarball.

Before this fix:

- The `_source` route accepted any encoded go-getter source, including `file://` and local paths, and fetched it with
  the user's credentials.
- Inbound `Authorization` and `Cookie` headers were forwarded to every upstream request, including provider download
  URLs on other hosts and plain `http` URLs. The `TF_TOKEN_<host>` fallback was also sent over `http`.
- Service discovery accepted `http://` service URLs.
- Redirects to another port on the same host kept the request's credentials, and `https` to `http` redirects were
  followed.
- The cache store was created with `0755` directories and `0644` files.
- Module tarballs kept symlinks that pointed outside the module.

## Changes

- `_source` URLs carry an HMAC of the source, signed with a random key per proxy run
  (`pkg/terraform/registry/module_source_policy.go`). Unsigned, forged, or other-run URLs get `403`. The cache key is
  still the source digest, so a new run still hits a warm cache.
- The proxy fetches only https archives, Git over https or SSH (including `git@host:org/repo`), Mercurial over https,
  S3, and OCI, judged on the go-getter detected form. Other sources (local paths, `file://`, `git::file://`) are passed
  to Terraform unchanged, as without the cache.
- Inbound `Authorization` and `Cookie` are forwarded only when the upstream URL is https and its host and port equal
  the route's registry host (`Route.CredentialHost`, `UpstreamRequest.CredentialHost`). The `TF_TOKEN_<host>` /
  `TOFU_TOKEN_<host>` fallback is sent over https only. `Proxy-Authorization` is never forwarded.
  A request to another host that no longer gets the inbound `Authorization` uses the token configured for that host, if
  there is one: `TF_TOKEN_<host>`, or the GitHub token for GitHub hosts. This is intended.
- Service discovery resolves service URLs against the discovery document and keeps only https results without a query or
  fragment; anything else falls back to the conventional `https://<host>/v1/...` path.
- The proxy's upstream client uses the new `http.WithStrictRedirects` option: credential headers are dropped when a
  redirect changes scheme, host, or port, and `https` to `http` redirects are refused (`ErrRedirectDowngrade`). Other
  clients are unchanged.
- When the lookup of one platform of a provider version fails (for example `401`, `403`, `429`, `5xx`, a timeout or a
  refused redirect), the list of the other platforms is served but not stored, so the next request looks it up again.
  Only a list whose missing platforms do not exist in the registry (`404`, `410`) is stored.
- The proxy store uses `0700` directories and `0600` files. `ensureLayout` creates the layout directories with `0700`
  and narrows existing ones on each run. When a directory cannot be narrowed and other users still have access, for
  example because it belongs to another user or is a symlink, a warning names it and says how to fix it; the run continues.
  Accounts that shared one cache directory lose access to it when its owner runs this version. Give each account its
  own `components.terraform.cache.location`. Going back to an earlier version does not restore the old permissions.
- Module tarballs leave out symlinks whose target is absolute or resolves outside the module, following any symlinks
  on the way; in-tree symlinks are kept.

## Validation

New tests fail without the change and pass with it; `go test ./pkg/terraform/... ./pkg/http/...` passes.


- `pkg/terraform/registry`: `TestModuleMirror_SourceServedOnlyWhenIssuedByThisRun`,
  `TestModuleMirror_SourceCacheSharedAcrossRuns`, `TestModuleMirror_LocalSourcesNotRewritten`,
  `TestModuleMirror_SignedLocalSourceRejected`, `TestModuleSourceAllowed`,
  `TestProviderMirror_CredentialsStayOnRegistryHost`, `TestDiscovery_RequiresHTTPSServiceURLs`,
  `TestTarGzDir_SkipsSymlinksOutsideRoot`, `TestSymlinkInTree`, `TestSymlinkInTree_FollowsSymlinksOnTheWay`.
- `pkg/http/proxy`: `TestBuildUpstreamRequest_CredentialsOnlyForRegistryHost`,
  `TestBuildUpstreamRequest_TFTokenNotSentOverHTTP`, `TestServer_RouteCredentialHostAppliedToFetches`,
  `TestServer_RejectedRouteIsForbidden`, `TestFileStore_OwnerOnlyPermissions`.
- `pkg/http`: `TestWithStrictRedirects_*`, `TestStrictRedirectPolicy_HopLimit`, `TestRedirectOrigin`.
- `pkg/terraform/cache`: `TestEnsureLayout_OwnerOnlyPermissions`, `TestNewUpstreamClient_StrictRedirects`.

## Follow-ups

None.

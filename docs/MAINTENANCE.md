# Maintenance notes

This repository packages the upstream ZakoAI Proxy (mizaawa/ZakoProxyCLI)
as an Android / KernelSU module. The `upstream/` tree is a source mirror
refreshed by the `sync-upstream` workflow every 12 hours; do not edit it
by hand — changes there are overwritten on the next sync. Local fixes for
the Android build belong in `patches/`.

## Release flow

- `sync-upstream` mirrors upstream, and when the mirror changes it builds
  the arm64 binary bundle and publishes it to the `module-latest`
  prerelease (`binary.json` + `zakoai-proxy-binary-*.zip`). Installed
  modules pick this up through the in-module binary update.
- `release-module` (manual, `workflow_dispatch`) builds the full KernelSU
  module zip (`zakoai-proxy-ksu-<version>.zip`) plus the binary bundle
  and publishes them under the version tag. Run it whenever module-side
  code (`module/`, `tools/zako-ctl/`, `scripts/`) changes or a fresh
  install package is needed; the README download name must match the
  published asset.

## Checks before merging module-side changes

- `bash -n module/*.sh module/bin/*.sh scripts/*.sh`
- `node --check module/webroot/app.js`
- `cd tools/zako-ctl && go vet ./... && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o /tmp/zako-ctl .`
- Upstream console: `cd upstream/web && npm test && npm run build`

## Version strings

`UPSTREAM_VERSION` tracks the mirrored upstream release.
`module/module.prop` carries the module version; `module/VERSION` is
rewritten at packaging time from the upstream `Cargo.toml`, so the copy
in the repo may lag behind `UPSTREAM_VERSION` between module releases.

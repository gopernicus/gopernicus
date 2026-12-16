# cms admin packages

The source of the `@gopernicus` cms admin packages, a pnpm workspace. It is not
a Go module. Hosts install the published packages from npm with any package
manager; this workspace is where they are written and tested.

| Package | What it is |
|---|---|
| [`@gopernicus/cms-client`](packages/cms-client) | Typed client for the cms admin JSON API, with the contract check. No React. |
| [`@gopernicus/cms-admin-kit`](packages/cms-admin-kit) | React field editors for every core kind, the block tree, and `kit.css`. React 19 and TipTap 3 are peers. |

```sh
pnpm install
pnpm typecheck
pnpm test
pnpm build
```

Node 22.18 or newer runs the tests directly from TypeScript, with no test
framework. Shipped front-end code follows the browser-support policy in the
repository's `CLAUDE.md`. Dependency versions are pinned exactly; peer
dependencies are ranges, so hosts choose their own React 19 and TipTap 3.

The kit's browser leg (Playwright and axe in Chromium, Firefox and WebKit)
needs Go: it starts `examples/minimal` with `CMS_KIT_DEMO=1`, which serves the
harness through `cms.AdminHandler` under the admin CSP and saves through the
real admin API. It is not part of `pnpm test`:

```sh
cd packages/cms-admin-kit
pnpm exec playwright install chromium firefox webkit
pnpm e2e
```

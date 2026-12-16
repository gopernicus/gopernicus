# cms admin packages

The source of the `@gopernicus` cms admin packages, a pnpm workspace. It is not
a Go module. Hosts install the published packages from npm with any package
manager; this workspace is where they are written and tested.

| Package | What it is |
|---|---|
| [`@gopernicus/cms-client`](packages/cms-client) | Typed client for the cms admin JSON API, with the contract check. No React. |

```sh
pnpm install
pnpm typecheck
pnpm test
pnpm build
```

Node 22.18 or newer runs the tests directly from TypeScript, with no test
framework. Shipped front-end code follows the browser-support policy in the
repository's `CLAUDE.md`.

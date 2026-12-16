// Bundles the harness into e2e/dist, the directory cms.AdminHandler serves at
// /studio in the examples/minimal kit demo.
import { build } from "esbuild";
import { copyFileSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const out = join(here, "dist");
rmSync(out, { recursive: true, force: true });
mkdirSync(join(out, "assets"), { recursive: true });

await build({
  entryPoints: [join(here, "harness.tsx")],
  bundle: true,
  format: "esm",
  target: "es2022",
  jsx: "automatic",
  outfile: join(out, "assets", "harness.js"),
  define: { "process.env.NODE_ENV": '"development"' },
  logLevel: "warning",
});
copyFileSync(join(here, "..", "src", "kit.css"), join(out, "assets", "kit.css"));
writeFileSync(join(out, "index.html"), `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>cms-admin-kit harness</title>
<link rel="stylesheet" href="/studio/assets/kit.css">
<script type="module" src="/studio/assets/harness.js"></script>
</head>
<body><div id="root"></div></body>
</html>
`);

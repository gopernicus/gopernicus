// Bundles the admin into e2e/dist for a fixed base path (BASE, default
// "/admin"; the e2e uses "/studio"), the directory cms.AdminHandler serves in
// examples/cms. index.html refers to its assets by absolute path under BASE.
import { build } from "esbuild";
import { copyFileSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const base = (process.env.BASE ?? "/admin").replace(/\/+$/, "");
const out = join(here, "dist");
rmSync(out, { recursive: true, force: true });
mkdirSync(join(out, "assets"), { recursive: true });

await build({
  entryPoints: [join(here, "entry.tsx")],
  bundle: true,
  format: "esm",
  target: "es2022",
  jsx: "automatic",
  outfile: join(out, "assets", "admin.js"),
  define: { "process.env.NODE_ENV": '"development"', __ADMIN_BASE__: JSON.stringify(base) },
  logLevel: "warning",
});
copyFileSync(join(here, "..", "..", "cms-admin-kit", "src", "kit.css"), join(out, "assets", "kit.css"));
copyFileSync(join(here, "..", "src", "admin.css"), join(out, "assets", "admin.css"));
writeFileSync(join(out, "index.html"), `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Admin</title>
<link rel="stylesheet" href="${base}/assets/kit.css">
<link rel="stylesheet" href="${base}/assets/admin.css">
<script type="module" src="${base}/assets/admin.js"></script>
</head>
<body><div id="root"></div></body>
</html>
`);

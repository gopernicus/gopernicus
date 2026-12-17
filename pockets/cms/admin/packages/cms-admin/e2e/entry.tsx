// The e2e's admin entry: what a host's admin/main.tsx looks like, plus a CSP
// violation log the specs read. Not shipped; built by e2e/build.mjs with the
// base path fixed at build time.

import { createAdmin } from "../src/index.ts";

declare const __ADMIN_BASE__: string;
declare global {
  interface Window { cspViolations: string[] }
}
window.cspViolations = [];
document.addEventListener("securitypolicyviolation", (e) => window.cspViolations.push(`${e.violatedDirective} ${e.blockedURI}`));

createAdmin({
  basePath: __ADMIN_BASE__,
  apiBase: __ADMIN_BASE__ + "/api",
  loginUrl: "/login",
  branding: { name: "Acme admin", accent: "#6d28d9" },
}).mount(document.getElementById("root")!);

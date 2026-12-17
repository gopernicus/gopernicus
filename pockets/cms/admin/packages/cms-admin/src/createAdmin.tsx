import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { AdminApp, type AdminOptions } from "./AdminApp.tsx";

/** A mounted admin. */
export interface MountedAdmin {
  /** Removes the admin from its element. */
  unmount(): void;
}

/**
 * Creates the stock admin. The host's entry module calls
 * createAdmin({ basePath: "/admin" }).mount(document.getElementById("root")!)
 * and links @gopernicus/cms-admin-kit/kit.css and @gopernicus/cms-admin/admin.css.
 */
export function createAdmin(options: AdminOptions = {}) {
  return {
    mount(el: Element): MountedAdmin {
      const root = createRoot(el);
      root.render(<StrictMode><AdminApp {...options} /></StrictMode>);
      return { unmount: () => root.unmount() };
    },
  };
}

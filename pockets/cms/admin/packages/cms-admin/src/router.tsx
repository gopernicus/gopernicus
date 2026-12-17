// A small router over the History API, with no dependency (the Navigation
// API is not Baseline Widely available). It tracks the path relative to the
// admin's base, follows back and forward through popstate, and takes over
// clicks on same-origin links into the app. A screen with unsaved changes
// registers a leave guard, asked before any in-app navigation.

import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type MouseEvent, type ReactNode } from "react";
import { absolutePath, appPath } from "./routes.ts";

export interface NavigateOptions {
  /** Replace the current history entry instead of adding one. */
  replace?: boolean;
  /** Skip the leave guard (the screen already settled its changes). */
  force?: boolean;
}

export interface RouterValue {
  /** The current path, relative to the base ("/" at the admin's home). */
  path: string;
  /** Goes to a relative path, asking the leave guard first. */
  navigate(to: string, options?: NavigateOptions): void;
  /** The absolute URL path of a relative one, for hrefs. */
  href(to: string): string;
  /** Takes over a click on an in-app link; put it on the app's root element. */
  onClick(e: MouseEvent<HTMLElement>): void;
  /** Sets the question asked before leaving, or null when leaving is free. */
  setLeaveGuard(message: string | null): void;
  /** True once, after an in-app navigation, until a screen title takes focus. */
  takeFocus(): boolean;
}

const RouterContext = createContext<RouterValue | null>(null);

export function RouterProvider({ base, children }: { base: string; children: ReactNode }) {
  const current = () => appPath(base, window.location.pathname) ?? "/";
  const [path, setPath] = useState(current);
  const guard = useRef<string | null>(null);
  const focusPending = useRef(false);
  const shown = useRef(window.location.href);

  const allowed = () => guard.current === null || window.confirm(guard.current);

  const navigate = useCallback((to: string, options: NavigateOptions = {}) => {
    if (!options.force && !allowed()) return;
    const url = absolutePath(base, to);
    if (options.replace) window.history.replaceState(null, "", url);
    else window.history.pushState(null, "", url);
    shown.current = window.location.href;
    focusPending.current = true;
    if (!options.replace) window.scrollTo(0, 0);
    setPath(current());
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [base]);

  useEffect(() => {
    const onPop = () => {
      const href = window.location.href;
      if (href.split("#")[0] === shown.current.split("#")[0]) {
        shown.current = href; // a fragment jump, such as the skip link
        return;
      }
      if (!allowed()) {
        // Back and forward cannot be cancelled; put the URL back.
        window.history.pushState(null, "", shown.current);
        return;
      }
      shown.current = href;
      focusPending.current = true;
      setPath(current());
    };
    const onUnload = (e: BeforeUnloadEvent) => {
      if (guard.current === null) return;
      e.preventDefault();
      e.returnValue = "";
    };
    window.addEventListener("popstate", onPop);
    window.addEventListener("beforeunload", onUnload);
    return () => {
      window.removeEventListener("popstate", onPop);
      window.removeEventListener("beforeunload", onUnload);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [base]);

  const value = useMemo<RouterValue>(() => ({
    path,
    navigate,
    href: (to) => absolutePath(base, to),
    onClick(e) {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      const a = (e.target as Element).closest?.("a[href]");
      if (!(a instanceof HTMLAnchorElement) || a.hasAttribute("download")) return;
      if (a.target && a.target !== "_self") return;
      const url = new URL(a.href);
      if (url.origin !== window.location.origin) return;
      if (url.pathname === window.location.pathname && url.hash) return; // in-page jump
      const to = appPath(base, url.pathname);
      if (to === null) return;
      e.preventDefault();
      navigate(to + url.search);
    },
    setLeaveGuard(message) { guard.current = message; },
    takeFocus() {
      const p = focusPending.current;
      focusPending.current = false;
      return p;
    },
  }), [path, navigate, base]);

  return <RouterContext.Provider value={value}>{children}</RouterContext.Provider>;
}

/** Reads the router; throws outside a RouterProvider. */
export function useRouter(): RouterValue {
  const v = useContext(RouterContext);
  if (!v) throw new Error("cms-admin: useRouter outside RouterProvider");
  return v;
}

/** While dirty, asks before leaving the screen: in-app navigation, back/forward, reload and close. */
export function useLeaveGuard(dirty: boolean, message = "You have unsaved changes. Leave and lose them?") {
  const { setLeaveGuard } = useRouter();
  useEffect(() => {
    setLeaveGuard(dirty ? message : null);
    return () => setLeaveGuard(null);
  }, [dirty, message, setLeaveGuard]);
}

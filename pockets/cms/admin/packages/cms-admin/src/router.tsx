// A small router over the History API, with no dependency (the Navigation
// API is not Baseline Widely available). It tracks the path relative to the
// admin's base, follows back and forward through popstate, and takes over
// clicks on same-origin links into the app. A screen with unsaved changes
// registers a leave guard, asked before any in-app navigation. A screen that
// can save on its own (autosave) also registers a settle step, which in-app
// navigation awaits first: it asks only when settling could not save.

import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type MouseEvent, type ReactNode } from "react";
import { absolutePath, appPath } from "./routes.ts";

export interface NavigateOptions {
  /** Replace the current history entry instead of adding one. */
  replace?: boolean;
  /** Skip the leave guard (the screen already settled its changes). */
  force?: boolean;
}

/**
 * What a settle step found: nothing is lost ("leave"), edits could not be
 * saved and leaving loses them ("ask"), or the screen showed why it must not
 * be left yet ("stay").
 */
export type Settled = "leave" | "ask" | "stay";

const defaultLeaveMessage = "You have unsaved changes. Leave and lose them?";

export interface RouterValue {
  /** The current path, relative to the base ("/" at the admin's home). */
  path: string;
  /** The current query string, "" or "?…" (a list's filters live here). */
  search: string;
  /**
   * Replaces the current entry's query string ("" or "?…"): no leave guard,
   * no new history entry, no focus or scroll change. Back returns to it.
   */
  setSearch(search: string): void;
  /** Goes to a relative path, asking the leave guard first. */
  navigate(to: string, options?: NavigateOptions): void;
  /** The absolute URL path of a relative one, for hrefs. */
  href(to: string): string;
  /** Takes over a click on an in-app link; put it on the app's root element. */
  onClick(e: MouseEvent<HTMLElement>): void;
  /** Sets the question asked before leaving, or null when leaving is free. */
  setLeaveGuard(message: string | null): void;
  /**
   * Sets the step in-app navigation awaits before leaving, or null. Back,
   * forward, reload and close cannot wait; they ask the leave guard alone.
   */
  setLeaveSettle(settle: (() => Promise<Settled>) | null): void;
  /** True once, after an in-app navigation, until a screen title takes focus. */
  takeFocus(): boolean;
}

const RouterContext = createContext<RouterValue | null>(null);

export function RouterProvider({ base, children }: { base: string; children: ReactNode }) {
  const current = () => appPath(base, window.location.pathname) ?? "/";
  const [path, setPath] = useState(current);
  const [search, setSearchState] = useState(() => window.location.search);
  const guard = useRef<string | null>(null);
  const settleStep = useRef<(() => Promise<Settled>) | null>(null);
  /** Bumped by each navigation, so only the latest one waiting on a settle step goes. */
  const attempt = useRef(0);
  const focusPending = useRef(false);
  const shown = useRef(window.location.href);

  const allowed = () => guard.current === null || window.confirm(guard.current);

  const navigate = useCallback((to: string, options: NavigateOptions = {}) => {
    const n = ++attempt.current;
    const settle = settleStep.current;
    if (!options.force && settle) {
      void settle().then((s) => {
        if (n !== attempt.current || s === "stay") return;
        if (s === "ask" && !window.confirm(guard.current ?? defaultLeaveMessage)) return;
        go(to, options);
      }, () => {
        if (n === attempt.current && window.confirm(guard.current ?? defaultLeaveMessage)) go(to, options);
      });
      return;
    }
    if (!options.force && !allowed()) return;
    go(to, options);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [base]);

  const go = (to: string, options: NavigateOptions) => {
    const url = absolutePath(base, to);
    if (options.replace) window.history.replaceState(null, "", url);
    else window.history.pushState(null, "", url);
    shown.current = window.location.href;
    focusPending.current = true;
    if (!options.replace) window.scrollTo(0, 0);
    setPath(current());
    setSearchState(window.location.search);
  };

  const setSearch = useCallback((next: string) => {
    if (next === window.location.search) return;
    window.history.replaceState(window.history.state, "", window.location.pathname + next + window.location.hash);
    shown.current = window.location.href;
    setSearchState(window.location.search);
  }, []);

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
      setSearchState(window.location.search);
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
    search,
    setSearch,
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
    setLeaveSettle(settle) { settleStep.current = settle; },
    takeFocus() {
      const p = focusPending.current;
      focusPending.current = false;
      return p;
    },
  }), [path, search, setSearch, navigate, base]);

  return <RouterContext.Provider value={value}>{children}</RouterContext.Provider>;
}

/** Reads the router; throws outside a RouterProvider. */
export function useRouter(): RouterValue {
  const v = useContext(RouterContext);
  if (!v) throw new Error("cms-admin: useRouter outside RouterProvider");
  return v;
}

/**
 * While dirty, asks before leaving the screen: in-app navigation,
 * back/forward, reload and close. settle, when given, runs before any in-app
 * navigation (whether or not dirty), which goes ahead on "leave", asks on
 * "ask" and stays on "stay". Keep settle's identity stable.
 */
export function useLeaveGuard(dirty: boolean, message = defaultLeaveMessage, settle?: () => Promise<Settled>) {
  const { setLeaveGuard, setLeaveSettle } = useRouter();
  useEffect(() => {
    setLeaveGuard(dirty ? message : null);
    return () => setLeaveGuard(null);
  }, [dirty, message, setLeaveGuard]);
  useEffect(() => {
    if (!settle) return;
    setLeaveSettle(settle);
    return () => setLeaveSettle(null);
  }, [settle, setLeaveSettle]);
}

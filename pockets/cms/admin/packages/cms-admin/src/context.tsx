// What every screen reads: the API client, the schema, the one-shot notice a
// screen leaves for the next ("Deleted …"), and the slug the server gave an
// entry just created when it is not the title's.

import { createContext, useContext, useEffect, useRef, type ReactNode } from "react";
import type { Client, ContentType, Schema } from "@gopernicus/cms-client";
import { loginHref } from "./boot.ts";
import { useRouter } from "./router.tsx";

export interface AdminContextValue {
  client: Client;
  schema: Schema;
  /** The admin's name, for document titles. */
  name: string;
  /** The host's login page, for the sign-in link a 401 on an action shows. */
  loginUrl: string | undefined;
  /** Where the entry preview lives: {previewBase}/{id}. Used when the schema's preview capability is on. */
  previewBase: string;
  /** Leaves a notice for the next screen to show; null clears it. */
  setNotice(message: string | null): void;
  notice: string | null;
  /** Leaves, for the editor that opens next, a slug the server assigned instead of the title-derived slug; null clears it. */
  setCreatedSlug(created: CreatedSlug | null): void;
  createdSlug: CreatedSlug | null;
}

/** A new entry that received a fallback slug or was moved off a taken or reserved slug. */
export interface CreatedSlug {
  id: string;
  slug: string;
  usedTypeSlug: boolean;
}

export const AdminContext = createContext<AdminContextValue | null>(null);

/** Reads the admin context; throws outside AdminApp. */
export function useAdmin(): AdminContextValue {
  const v = useContext(AdminContext);
  if (!v) throw new Error("cms-admin: useAdmin outside AdminApp");
  return v;
}

/** The content types the entry screens edit: singletons open in the settings screen. */
export function editableType(schema: Schema, slug: string): ContentType | undefined {
  return schema.types.find((t) => t.slug === slug && !t.singleton);
}

/** The singleton types the settings screen edits. */
export function settingsType(schema: Schema, slug: string): ContentType | undefined {
  return schema.types.find((t) => t.slug === slug && t.singleton);
}

/**
 * A screen's level-1 heading. It names the document, and after an in-app
 * navigation it takes focus, so a screen reader announces the new screen and
 * Tab continues from the top of it.
 */
export function ScreenTitle({ children, title }: { children: ReactNode; title?: string }) {
  const { takeFocus } = useRouter();
  const { name } = useAdmin();
  const ref = useRef<HTMLHeadingElement>(null);
  const text = title ?? (typeof children === "string" ? children : "");
  useEffect(() => {
    document.title = text ? `${text} · ${name}` : name;
  }, [text, name]);
  useEffect(() => {
    if (takeFocus()) ref.current?.focus();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return <h1 ref={ref} tabIndex={-1} className="gp-admin__title">{children}</h1>;
}

/**
 * What a 401 on an action shows, in place: the screen stays mounted, so its
 * unsaved edits survive. The sign-in link opens in a new tab and returns to
 * this page there; the editor retries here.
 */
export function SessionEnded() {
  const { loginUrl } = useAdmin();
  const here = window.location.pathname + window.location.search;
  return (
    <>
      Your session ended. Sign in again in a new tab, then retry.
      {loginUrl && (
        <>
          {" "}
          <a href={loginHref(loginUrl, here, window.location.origin)} target="_blank" rel="noopener">Sign in (opens a new tab)</a>
        </>
      )}
    </>
  );
}

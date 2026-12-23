// The kit's shared context: the API slice the pickers use, the schema, the
// editor registry, and one status region for announcements.

import { createContext, useCallback, useContext, useMemo, useRef, type ComponentType, type ReactNode } from "react";
import type { Asset, Entry, EntryListQuery, EntrySummary, Field, JsonValue, MediaListQuery, Page, Schema } from "@gopernicus/cms-client";
import type { FieldErrors } from "./fieldErrors.ts";

/** The slice of @gopernicus/cms-client the kit's pickers call. A Client satisfies it. */
export interface KitClient {
  entries: {
    list(query: EntryListQuery): Promise<Page<EntrySummary>>;
    get(id: string): Promise<Entry>;
  };
  media: {
    /** A page of assets, newest first. */
    list(query?: MediaListQuery): Promise<Page<Asset>>;
    get(id: string): Promise<Asset>;
    upload(file: Blob, filename?: string): Promise<Asset>;
    /** Optional: without it the media picker offers no alt text for uploads. */
    updateAlt?(id: string, alt: string): Promise<Asset>;
  };
}

/** What every field editor receives. */
export interface EditorProps {
  field: Field;
  value: JsonValue | undefined;
  /** Undefined unsets the field. */
  onChange(value: JsonValue | undefined): void;
  /** The control's DOM id; the field's label targets it. */
  id: string;
  /** The id of the field's label element, for controls a <label for> cannot name. */
  labelId: string;
  /** The ids of the field's help text and error message, when it has them. */
  describedBy: string | undefined;
  /** True while the field has an error: set aria-invalid on the control. */
  invalid?: boolean;
  /** Errors inside a list or blocks value, keyed by "<itemId>.<path>". */
  errors?: FieldErrors | undefined;
  /** Nesting level of list and blocks fields: 1 at the top. */
  depth: number;
}

export interface EditorDef {
  component: ComponentType<EditorProps>;
  /** Render inside a fieldset with a legend, for editors made of several controls. */
  group?: boolean;
}

/** Field kind → editor. Core kinds are pre-registered; plugins add theirs. */
export type EditorRegistry = Record<string, EditorDef>;

export interface KitContextValue {
  client: KitClient;
  schema: Schema;
  editors: EditorRegistry;
  /** Sets the kit's single status message (one announcement per action). */
  announce(message: string): void;
}

const KitContext = createContext<KitContextValue | null>(null);

export interface KitProviderProps {
  client: KitClient;
  schema: Schema;
  editors: EditorRegistry;
  children: ReactNode;
}

/** Provides the kit context and renders its status region. */
export function KitProvider({ client, schema, editors, children }: KitProviderProps) {
  const status = useRef<HTMLParagraphElement>(null);
  const announce = useCallback((message: string) => {
    if (status.current) status.current.textContent = message;
  }, []);
  const value = useMemo(() => ({ client, schema, editors, announce }), [client, schema, editors, announce]);
  return (
    <KitContext.Provider value={value}>
      {children}
      <p ref={status} role="status" className="gp-visually-hidden" />
    </KitContext.Provider>
  );
}

/** Reads the kit context; throws outside a KitProvider. */
export function useKit(): KitContextValue {
  const v = useContext(KitContext);
  if (!v) throw new Error("cms-admin-kit: wrap the form in <KitProvider>");
  return v;
}

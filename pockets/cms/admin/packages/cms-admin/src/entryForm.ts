// The entry editor's form state and how a refused write's field errors land on
// it. Pure, so it is tested without a browser.

import type { ContentType, Draft, Entry, EntryInput, FieldError, JsonValue } from "@gopernicus/cms-client";

/** Everything the editor edits. The status is not here: Publish and Unpublish change it. */
export interface EntryForm {
  title: string;
  slug: string;
  excerpt: string;
  /** A richtext document; undefined when empty. */
  body: JsonValue | undefined;
  /** Not shown; kept so a save does not clear it. */
  author: string;
  template: string;
  parent_id: string;
  menu_order: number;
  fields: Record<string, JsonValue>;
  term_ids: string[];
}

/** The spine inputs a server path can name directly. */
export const SPINE_FIELDS = ["title", "slug", "template", "body", "excerpt", "parent_id", "menu_order"] as const;
export type SpineField = (typeof SPINE_FIELDS)[number];

/** The labels the editor shows for the spine inputs. */
export const SPINE_LABELS: Readonly<Record<SpineField, string>> = {
  title: "Title",
  slug: "Slug",
  template: "Template",
  body: "Body",
  excerpt: "Excerpt",
  parent_id: "Parent",
  menu_order: "Menu order",
};

/** The prefix the server puts on a type's own fields. */
const FIELDS_PREFIX = "fields.";

/** Field errors sorted by where they land. */
export interface RoutedErrors {
  /** Messages for the spine inputs. */
  spine: Partial<Record<SpineField, string>>;
  /** Messages for the type's fields, keyed by path without "fields." (FieldList's errors prop). */
  fields: Record<string, string>;
  /** Messages no input shows, for the form-level message. */
  form: string[];
}

/** The form for an entry: its saved draft when there is one, otherwise the entry. */
export function formFromEntry(e: Entry, draft: Draft | null): EntryForm {
  const src = draft ?? e;
  return {
    title: src.title,
    slug: src.slug || e.slug,
    excerpt: src.excerpt,
    body: src.body ?? undefined,
    author: src.author,
    template: src.template,
    parent_id: src.parent_id,
    menu_order: src.menu_order,
    fields: { ...src.fields },
    term_ids: [...src.term_ids],
  };
}

/** The write for a form. Parent and menu order go only to hierarchical types. */
export function inputFromForm(f: EntryForm, type: Pick<ContentType, "hierarchical">): EntryInput {
  const input: EntryInput = {
    title: f.title,
    slug: f.slug,
    excerpt: f.excerpt,
    body: f.body ?? null,
    author: f.author,
    template: f.template,
    fields: f.fields,
    term_ids: f.term_ids,
  };
  if (type.hierarchical) {
    input.parent_id = f.parent_id;
    input.menu_order = f.menu_order;
  }
  return input;
}

/** Reports whether two forms hold the same values (key order and term order ignored). */
export function sameForm(a: EntryForm, b: EntryForm): boolean {
  const norm = (f: EntryForm) => canonical({ ...f, term_ids: [...f.term_ids].sort() });
  return JSON.stringify(norm(a)) === JSON.stringify(norm(b));
}

/**
 * The spine inputs the editor renders for a type: the template select only
 * with more than one template, parent and menu order only when hierarchical.
 */
export function renderedSpine(type: Pick<ContentType, "templates" | "hierarchical">): ReadonlySet<SpineField> {
  const out = new Set<SpineField>(["title", "slug", "body", "excerpt"]);
  if (type.templates.length > 1) out.add("template");
  if (type.hierarchical) {
    out.add("parent_id");
    out.add("menu_order");
  }
  return out;
}

/**
 * Sorts a refused write's field errors. A spine path lands on its input when
 * rendered holds it; a "fields." path lands on the type's field when
 * label(path without the prefix) finds one; anything else goes to the
 * form-level message.
 */
export function routeErrors(
  errors: readonly FieldError[],
  label: (fieldPath: string) => string | undefined,
  rendered: ReadonlySet<SpineField>,
): RoutedErrors {
  const out: RoutedErrors = { spine: {}, fields: {}, form: [] };
  for (const e of errors) {
    if ((SPINE_FIELDS as readonly string[]).includes(e.field)) {
      const key = e.field as SpineField;
      const message = sentence(SPINE_LABELS[key], e.message);
      if (rendered.has(key)) out.spine[key] = message;
      else out.form.push(message);
      continue;
    }
    if (e.field.startsWith(FIELDS_PREFIX)) {
      const path = e.field.slice(FIELDS_PREFIX.length);
      const l = label(path);
      if (l !== undefined) {
        out.fields[path] = sentence(l, e.message);
        continue;
      }
    }
    out.form.push(e.field ? `${e.field}: ${e.message}` : e.message);
  }
  return out;
}

/** The errors left after the editor changes key: a key's own errors and those below it go. */
export function clearFieldErrors(errors: Readonly<Record<string, string>>, key: string): Record<string, string> {
  return Object.fromEntries(Object.entries(errors).filter(([p]) => p !== key && !p.startsWith(key + ".")));
}

/**
 * A field error as a sentence: the server sends a fragment ("is required"),
 * shown as "Question is required." A message that is already a sentence is
 * kept as it is.
 */
export function sentence(label: string, message: string): string {
  const m = message.trim();
  if (m === "") return `${label} is not valid.`;
  if (/^[A-Z]/.test(m)) return /[.!?]$/.test(m) ? m : m + ".";
  return `${label} ${m}${/[.!?]$/.test(m) ? "" : "."}`;
}

function canonical(v: unknown): unknown {
  if (Array.isArray(v)) return v.map(canonical);
  if (v && typeof v === "object") {
    return Object.fromEntries(Object.keys(v).sort().filter((k) => (v as Record<string, unknown>)[k] !== undefined)
      .map((k) => [k, canonical((v as Record<string, unknown>)[k])]));
  }
  return v;
}

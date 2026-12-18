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

/** Latin-1 accented letters the server folds to their ASCII base when it makes a slug. */
const ACCENT_FOLD: Readonly<Record<string, string>> = {
  à: "a", á: "a", â: "a", ã: "a", ä: "a", å: "a", è: "e", é: "e", ê: "e", ë: "e",
  ì: "i", í: "i", î: "i", ï: "i", ò: "o", ó: "o", ô: "o", õ: "o", ö: "o",
  ù: "u", ú: "u", û: "u", ü: "u", ý: "y", ÿ: "y", ñ: "n", ç: "c", ß: "s",
};

/**
 * The slug the server derives from a title (sdk.Slugify): lowercased, common
 * accents folded, other runs outside [a-z0-9] collapsed to one hyphen, ends
 * trimmed. A new entry whose slug differs had its title's slug taken or
 * reserved, and the server moved it to a free suffix.
 */
export function titleSlug(title: string): string {
  let out = "";
  let hyphen = false;
  for (const raw of title.trim()) {
    // Go lowers rune by rune with the simple mapping; JS's full mapping can
    // give several code points (İ → i + U+0307), so keep the first, as Go does.
    const lower = [...raw.toLowerCase()][0] ?? raw;
    const c = ACCENT_FOLD[lower] ?? lower;
    if ((c >= "a" && c <= "z") || (c >= "0" && c <= "9")) {
      out += c;
      hyphen = false;
    } else if (!hyphen && out !== "") {
      out += "-";
      hyphen = true;
    }
  }
  return out.replace(/^-+|-+$/g, "");
}

/** The prefix the server puts on a type's own fields. */
const FIELDS_PREFIX = "fields.";

/** One value this tab holds that the server does not, as text to copy. */
export interface UnsavedValue {
  key: string;
  label: string;
  value: string;
}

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

/** The values the editor shows in plain controls (or not at all), which a save can replace in place. */
const ADOPTABLE = ["title", "slug", "excerpt", "author", "template", "parent_id", "menu_order", "term_ids"] as const;

/** What a save left: the form to show, the form the save stands for, and whether anything differs unseen. */
export interface Adopted {
  /** current with the server's value for each plain control the editor left alone since sending. */
  form: EntryForm;
  /** sent with the server's plain values: the form as the save left it. */
  echo: EntryForm;
  /**
   * The server stored a body or field value that differs from what was sent.
   * Those editors keep their own state, so they are not replaced in place;
   * the editor says "Some values were adjusted when saved" instead of a bare
   * "Saved".
   */
  adjusted: boolean;
}

/**
 * Reconciles a save's response (saved) with what it sent. The server may
 * normalize a value (a cleared slug comes back as the entry's slug): a plain
 * control takes the stored value unless the editor changed it since sending,
 * so the form never shows "Saved" over values the server does not have.
 */
export function adoptSaved(sent: EntryForm, saved: EntryForm, current: EntryForm): Adopted {
  const same = (a: unknown, b: unknown) => JSON.stringify(canonical(a)) === JSON.stringify(canonical(b));
  const sorted = (f: EntryForm, k: (typeof ADOPTABLE)[number]) => (k === "term_ids" ? [...f.term_ids].sort() : f[k]);
  const echo: EntryForm = { ...sent };
  let form = current;
  for (const k of ADOPTABLE) {
    if (same(sorted(sent, k), sorted(saved, k))) continue;
    (echo as unknown as Record<string, unknown>)[k] = saved[k];
    if (same(sorted(current, k), sorted(sent, k))) form = { ...form, [k]: saved[k] };
  }
  return { form, echo, adjusted: !same(sent.body, saved.body) || !same(sent.fields, saved.fields) };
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

/**
 * The values form holds that differ from saved, labelled and as plain text, so
 * the stale dialog can show them for copying: spine inputs first, then the
 * type's fields in schema order. termName names a term ID.
 */
export function unsavedValues(
  form: EntryForm,
  saved: EntryForm,
  type: Pick<ContentType, "fields">,
  termName: (id: string) => string,
): UnsavedValue[] {
  const out: UnsavedValue[] = [];
  const differs = (a: unknown, b: unknown) => JSON.stringify(canonical(a)) !== JSON.stringify(canonical(b));
  for (const key of SPINE_FIELDS) {
    if (!differs(form[key], saved[key])) continue;
    const v = form[key];
    out.push({ key, label: SPINE_LABELS[key], value: key === "body" ? docText(v) : String(v ?? "") });
  }
  if (differs([...form.term_ids].sort(), [...saved.term_ids].sort())) {
    out.push({ key: "term_ids", label: "Categories and tags", value: form.term_ids.map(termName).join(", ") });
  }
  const keys = [...type.fields.map((f) => f.key), ...Object.keys(form.fields).filter((k) => !type.fields.some((f) => f.key === k))];
  for (const key of keys) {
    if (!differs(form.fields[key], saved.fields[key])) continue;
    const v = form.fields[key];
    const label = type.fields.find((f) => f.key === key)?.label || key;
    out.push({ key: `fields.${key}`, label, value: v === undefined ? "" : typeof v === "string" ? v : JSON.stringify(v, null, 2) });
  }
  return out;
}

/** The text of a rich-text document, one line per block. */
export function docText(doc: unknown): string {
  const lines: string[] = [];
  const walk = (node: unknown, line: string[]): void => {
    if (!node || typeof node !== "object") return;
    const n = node as { type?: unknown; text?: unknown; content?: unknown };
    if (typeof n.text === "string") line.push(n.text);
    if (n.type === "hardBreak") line.push("\n");
    if (!Array.isArray(n.content)) return;
    const inline = n.content.every((c) => c && typeof c === "object" && ("text" in c || (c as { type?: unknown }).type === "hardBreak"));
    if (inline) {
      const own: string[] = [];
      for (const c of n.content) walk(c, own);
      lines.push(own.join(""));
      return;
    }
    for (const c of n.content) walk(c, line);
  };
  walk(doc, []);
  return lines.join("\n");
}

function canonical(v: unknown): unknown {
  if (Array.isArray(v)) return v.map(canonical);
  if (v && typeof v === "object") {
    return Object.fromEntries(Object.keys(v).sort().filter((k) => (v as Record<string, unknown>)[k] !== undefined)
      .map((k) => [k, canonical((v as Record<string, unknown>)[k])]));
  }
  return v;
}

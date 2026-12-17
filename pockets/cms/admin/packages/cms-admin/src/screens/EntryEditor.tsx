// The entry editor: the spine (title, slug, body, excerpt) and the type's
// fields in the main column; status, publishing, template, hierarchy and
// terms in the sidebar. Save writes the working copy when the server has one,
// otherwise the entry. Publish saves first. A refused write's field errors
// land on their editors, and focus moves to the first.

import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import type { Entry, Field, Term } from "@gopernicus/cms-client";
import { Confirm, EntryPicker, FieldEditor, FieldList, fieldAt, formMessage, useKit } from "@gopernicus/cms-admin-kit";
import { statusOf } from "../boot.ts";
import { editableType, ScreenTitle, SessionEnded, useAdmin } from "../context.tsx";
import {
  clearFieldErrors, formFromEntry, inputFromForm, renderedSpine, routeErrors, sameForm,
  type EntryForm, type RoutedErrors, type SpineField,
} from "../entryForm.ts";
import { useLeaveGuard, useRouter } from "../router.tsx";
import { routePath } from "../routes.ts";
import { formatTime, statusLabel } from "./format.ts";

const bodyField: Field = { key: "body", label: "Body", kind: "richtext", required: false };
const noErrors: RoutedErrors = { spine: {}, fields: {}, form: [] };

type Busy = "" | "save" | "publish" | "unpublish" | "delete";

interface Loaded {
  entry: Entry;
  /** The values last written to the server; the form is dirty when it differs. */
  saved: EntryForm;
  categories: Term[];
  tags: Term[];
}

export function EntryEditor({ type, id }: { type: string; id: string }) {
  const { client, schema, setNotice } = useAdmin();
  const { announce } = useKit();
  const { navigate, href } = useRouter();
  const ct = editableType(schema, type)!;
  const singular = (ct.singular || ct.slug).toLowerCase();
  const workingCopy = schema.capabilities.working_copy;

  const [loaded, setLoaded] = useState<Loaded | null>(null);
  const [loadError, setLoadError] = useState<{ title: string; message: string } | null>(null);
  const [form, setForm] = useState<EntryForm | null>(null);
  const [busy, setBusy] = useState<Busy>("");
  const [errors, setErrors] = useState<RoutedErrors>(noErrors);
  const [formError, setFormError] = useState("");
  const [sessionEnded, setSessionEnded] = useState(false);
  const [state, setState] = useState("");
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [focusErrors, setFocusErrors] = useState(0);
  const formRef = useRef<HTMLFormElement>(null);

  useEffect(() => {
    let live = true;
    (async () => {
      const [entry, categories, tags] = await Promise.all([
        client.entries.get(id), client.terms.list("category"), client.terms.list("tag"),
      ]);
      const draft = workingCopy && entry.has_draft ? await client.drafts.get(id) : null;
      if (!live) return;
      const f = formFromEntry(entry, draft);
      setLoaded({ entry, saved: f, categories: categories.items, tags: tags.items });
      setForm(f);
    })().catch((err: unknown) => {
      if (!live) return;
      const s = statusOf(err);
      setLoadError(s === 404 ? { title: "Entry not found", message: `There is no ${singular} with this ID. It may have been deleted.` }
        : s === 403 ? { title: "You don't have access", message: formMessage(err) }
        : { title: `Couldn't load the ${singular}`, message: formMessage(err) });
    });
    return () => { live = false; };
  }, [client, id, workingCopy, singular]);

  const dirty = !!form && !!loaded && !sameForm(form, loaded.saved);
  useLeaveGuard(dirty);

  // After a refused write, move focus to the first field that shows an error.
  useEffect(() => {
    if (focusErrors === 0) return;
    // The first invalid control, or the first field message whose editor
    // marks no control (a group field from a plugin, say).
    const hit = formRef.current?.querySelector<HTMLElement>('[aria-invalid="true"], .gp-field__error');
    if (!hit) return;
    const el = hit.matches(".gp-field__error")
      ? hit.closest<HTMLElement>(".gp-field")?.querySelector<HTMLElement>('[aria-invalid="true"]') ?? hit.closest<HTMLElement>(".gp-field") ?? hit
      : hit;
    for (let d = el.closest("details:not([open])"); d; d = d.parentElement?.closest("details:not([open])") ?? null) {
      (d as HTMLDetailsElement).open = true;
    }
    const target = el.matches(".gp-field")
      ? el.querySelector<HTMLElement>("input, select, textarea, button, [contenteditable='true']") ?? el
      : el;
    target.focus();
  }, [focusErrors]);

  // One heading for every state, so the focus it takes on arrival survives
  // the load.
  const header = (text: string, title?: string) => (
    <div className="gp-admin__heading">
      <ScreenTitle {...(title ? { title } : {})}>{text}</ScreenTitle>
      <a href={href(routePath({ name: "list", type }))}>All {ct.plural.toLowerCase()}</a>
    </div>
  );
  if (loadError) {
    return (
      <>
        {header(loadError.title)}
        <p>{loadError.message}</p>
      </>
    );
  }
  if (!loaded || !form) {
    return (
      <>
        {header(`Edit ${singular}`)}
        <p>Loading…</p>
      </>
    );
  }
  const { entry } = loaded;

  const set = <K extends keyof EntryForm>(key: K, value: EntryForm[K]) => {
    setForm((f) => f && { ...f, [key]: value });
    if (key in errors.spine) {
      setErrors((e) => {
        const next = { ...e.spine };
        delete next[key as SpineField];
        return { ...e, spine: next };
      });
    }
  };
  const setField = (key: string, value: EntryForm["fields"][string] | undefined) => {
    setForm((f) => {
      if (!f) return f;
      const fields = { ...f.fields };
      if (value === undefined) delete fields[key];
      else fields[key] = value;
      return { ...f, fields };
    });
    setErrors((e) => ({ ...e, fields: clearFieldErrors(e.fields, key) }));
  };

  /**
   * Shows a refused write: field errors on their editors, the rest at form
   * level. lead opens each message ("Couldn't save"). A 401 keeps the screen
   * and its edits, and says so in place.
   */
  function refused(err: unknown, action: string, lead = `Couldn't ${action}`) {
    const s = statusOf(err);
    setSessionEnded(s === 401);
    const fields = (err as { fields?: { field: string; message: string; code?: string }[] }).fields ?? [];
    if (fields.length > 0) {
      const routed = routeErrors(fields, (path) => {
        const f = fieldAt(path, ct.fields, form!.fields, schema.blocks);
        return f && (f.label || f.key);
      }, renderedSpine(ct));
      setErrors(routed);
      const placed = fields.length - routed.form.length;
      setFormError(routed.form.length ? `${lead}: ${routed.form.join("\n")}` : "");
      setState(placed ? `${lead}: fix the highlighted ${placed === 1 ? "field" : "fields"}.` : routed.form.length ? `${lead}.` : "");
      if (placed) setFocusErrors((n) => n + 1);
      return;
    }
    setErrors(noErrors);
    setState(lead === `Couldn't ${action}` ? "" : `${lead}.`);
    if (s === 401) setFormError("");
    else if (s === 403) setFormError(`You don't have permission to ${action} this ${singular}: ${formMessage(err)}`);
    else if (s === 409) setFormError(`${lead}: ${formMessage(err)}. Another entry may already use this slug.`);
    else setFormError(`${lead}: ${formMessage(err)}`);
  }

  /** Writes the form; true when it was saved. */
  async function save(action = "save"): Promise<boolean> {
    const sent = form!;
    const input = inputFromForm(sent, ct);
    try {
      if (workingCopy) {
        await client.drafts.save(id, input);
        setLoaded((l) => l && { ...l, entry: { ...l.entry, has_draft: true }, saved: sent });
      } else {
        const e = await client.entries.update(id, { ...input, status: loaded!.entry.status });
        setLoaded((l) => l && { ...l, entry: e, saved: sent });
      }
      setErrors(noErrors);
      setFormError("");
      setSessionEnded(false);
      return true;
    } catch (err) {
      refused(err, action);
      return false;
    }
  }

  async function run(kind: Busy, work: () => Promise<void>) {
    if (busy) return;
    setBusy(kind);
    try {
      await work();
    } finally {
      setBusy("");
    }
  }

  // Without a working copy, saving a published entry changes the live page.
  const liveUpdate = !workingCopy && entry.status === "published";
  const onSave = () => run("save", async () => {
    if (await save(liveUpdate ? "update" : "save")) {
      const msg = workingCopy
        ? entry.status === "published"
          ? "Saved as a draft. Publish changes to update the site."
          : "Saved as a draft. Publish to put it on the site."
        : liveUpdate ? `Updated the live page at ${formatTime(new Date())}.`
        : `Saved at ${formatTime(new Date())}.`;
      setState(msg);
      announce(msg);
    }
  });

  const onPublish = () => run("publish", async () => {
    const savedFirst = dirty;
    if (savedFirst && !(await save("publish"))) return;
    try {
      const e = await client.entries.publish(id);
      setLoaded((l) => l && { ...l, entry: e, saved: form! });
      setErrors(noErrors);
      setFormError("");
      setSessionEnded(false);
      const msg = `Published at ${formatTime(new Date())}.`;
      setState(msg);
      announce(msg);
    } catch (err) {
      // The save went through; say so, so the editor knows the edits are kept.
      refused(err, "publish", savedFirst ? `${workingCopy ? "Saved as a draft" : "Saved"}, but couldn't publish` : undefined);
    }
  });

  const onUnpublish = () => run("unpublish", async () => {
    try {
      const e = await client.entries.unpublish(id);
      setLoaded((l) => l && { ...l, entry: e });
      const msg = `Unpublished. The ${singular} is a draft and off the site.`;
      setState(msg);
      announce(msg);
    } catch (err) {
      refused(err, "unpublish");
    }
  });

  const onDelete = () => run("delete", async () => {
    try {
      await client.entries.remove(id);
      const msg = `Deleted “${loaded.saved.title || entry.slug}”.`;
      setNotice(msg);
      announce(msg);
      navigate(routePath({ name: "list", type }), { force: true });
    } catch (err) {
      refused(err, "delete");
    }
  });

  const spine = errors.spine;
  const published = entry.status === "published";
  const pendingDraft = published && workingCopy && entry.has_draft;
  return (
    <>
      {header(loaded.saved.title || `Untitled ${singular}`, `Edit ${singular}: ${loaded.saved.title}`)}
      <form ref={formRef} className="gp-editor" noValidate aria-label={`Edit ${singular}`}
        onSubmit={(e) => { e.preventDefault(); void onSave(); }}>
        {(formError || sessionEnded) && (
          <p className="gp-error gp-editor__form-error" role="alert">{sessionEnded ? <SessionEnded /> : formError}</p>
        )}
        <div className="gp-editor__grid">
          <div className="gp-editor__main">
            <SpineInput name="title" label="Title" required error={spine.title} value={form.title} onChange={(v) => set("title", v)} large />
            <SpineInput name="slug" label="Slug" error={spine.slug} value={form.slug} onChange={(v) => set("slug", v)}
              help="Part of the entry's public URL. Changing it moves the page to a new URL, and the old one stops working." />
            <FieldEditor field={bodyField} value={form.body} onChange={(v) => set("body", v)} idPrefix="gp-entry" error={spine.body} />
            <SpineInput name="excerpt" label="Excerpt" multiline error={spine.excerpt} value={form.excerpt} onChange={(v) => set("excerpt", v)}
              help="A short summary for lists and search results." />
            {ct.fields.length > 0 && (
              <div className="gp-editor__fields">
                <FieldList fields={ct.fields} values={form.fields} onChange={setField} errors={errors.fields} />
              </div>
            )}
          </div>
          <div className="gp-editor__side">
            <section className="gp-panel" aria-labelledby="gp-panel-publish">
              <h2 id="gp-panel-publish" className="gp-panel__title">Publish</h2>
              <p className="gp-editor__status">
                <span className={`gp-admin__status gp-admin__status--${entry.status}`}>{statusLabel(entry.status)}</span>
                {pendingDraft && <span className="gp-help"> Draft changes are saved but not live.</span>}
              </p>
              <div className="gp-actions">
                <button type="submit" className={liveUpdate ? "gp-button gp-button--primary" : "gp-button"} aria-busy={busy === "save"}>
                  {liveUpdate ? "Update" : "Save"}
                </button>
                {!liveUpdate && (
                  <button type="button" className="gp-button gp-button--primary" aria-busy={busy === "publish"} onClick={() => void onPublish()}>
                    {pendingDraft ? "Publish changes" : "Publish"}
                  </button>
                )}
                {published && (
                  <button type="button" className="gp-button" aria-busy={busy === "unpublish"} onClick={() => void onUnpublish()}>Unpublish</button>
                )}
              </div>
              <p className="gp-editor__state" data-testid="editor-state">{dirty ? "Unsaved changes" : state}</p>
              <button type="button" className="gp-button gp-button--danger" onClick={() => setConfirmDelete(true)}>Delete {singular}</button>
            </section>
            {(ct.templates.length > 1 || ct.hierarchical) && (
              <section className="gp-panel" aria-labelledby="gp-panel-attributes">
                <h2 id="gp-panel-attributes" className="gp-panel__title">Attributes</h2>
                {ct.templates.length > 1 && (
                  <SpineSelect name="template" label="Template" error={spine.template} value={form.template}
                    options={ct.templates.includes(form.template) || !form.template ? ct.templates : [form.template, ...ct.templates]}
                    onChange={(v) => set("template", v)} />
                )}
                {ct.hierarchical && (
                  <>
                    <ParentField type={ct.slug} self={id} value={form.parent_id} error={spine.parent_id} onChange={(v) => set("parent_id", v)} />
                    <SpineInput name="menu_order" label="Menu order" error={spine.menu_order} number
                      value={String(form.menu_order)} onChange={(v) => set("menu_order", Number.parseInt(v, 10) || 0)}
                      help="Lower numbers come first among siblings." />
                  </>
                )}
              </section>
            )}
            <TermBoxes legend="Categories" terms={loaded.categories} tree value={form.term_ids} onChange={(v) => set("term_ids", v)} />
            <TermBoxes legend="Tags" terms={loaded.tags} value={form.term_ids} onChange={(v) => set("term_ids", v)} />
          </div>
        </div>
      </form>
      <Confirm
        open={confirmDelete} title={`Delete “${loaded.saved.title || entry.slug}”?`}
        message={`The ${singular} is removed from the site and the admin. This can't be undone.`} confirmLabel={`Delete ${singular}`}
        onClose={(ok) => { setConfirmDelete(false); if (ok) void onDelete(); }}
      />
    </>
  );
}

/** A spine text input with its label, help and error. */
function SpineInput({ name, label, value, onChange, error, help, required, multiline, large, number }: {
  name: SpineField; label: string; value: string; onChange(v: string): void; error: string | undefined;
  help?: string; required?: boolean; multiline?: boolean; large?: boolean; number?: boolean;
}) {
  const id = `gp-entry-${name}`;
  const describedBy = [help ? `${id}-help` : "", error ? `${id}-error` : ""].filter(Boolean).join(" ") || undefined;
  const common = {
    id, name, "aria-invalid": !!error, "aria-describedby": describedBy, value,
    className: ["gp-input", large ? "gp-admin__title-input" : ""].filter(Boolean).join(" "),
  };
  return (
    <div className="gp-field">
      <label htmlFor={id}>{label}{required && <span className="gp-required" aria-hidden="true"> *</span>}</label>
      {help && <p id={`${id}-help`} className="gp-help">{help}</p>}
      {multiline
        ? <textarea {...common} rows={3} onChange={(e) => onChange(e.target.value)} />
        : <input {...common} type={number ? "number" : "text"} inputMode={number ? "numeric" : undefined} required={required}
            autoComplete="off" spellCheck={name === "slug" ? false : undefined} onChange={(e) => onChange(e.target.value)} />}
      {error && <p id={`${id}-error`} className="gp-error">{error}</p>}
    </div>
  );
}

function SpineSelect({ name, label, value, options, onChange, error }: {
  name: SpineField; label: string; value: string; options: readonly string[]; onChange(v: string): void; error: string | undefined;
}) {
  const id = `gp-entry-${name}`;
  return (
    <div className="gp-field">
      <label htmlFor={id}>{label}</label>
      <select id={id} name={name} className="gp-select" value={value} aria-invalid={!!error}
        aria-describedby={error ? `${id}-error` : undefined} onChange={(e) => onChange(e.target.value)}>
        {!value && <option value="">Default</option>}
        {options.map((o) => <option key={o} value={o}>{o}</option>)}
      </select>
      {error && <p id={`${id}-error`} className="gp-error">{error}</p>}
    </div>
  );
}

/** The parent of a hierarchical entry, chosen through the kit's entry picker. */
function ParentField({ type, self, value, onChange, error }: {
  type: string; self: string; value: string; onChange(v: string): void; error: string | undefined;
}) {
  const { client } = useAdmin();
  const [title, setTitle] = useState("");
  const [open, setOpen] = useState(false);
  const id = "gp-entry-parent_id";
  useEffect(() => {
    if (!value) { setTitle(""); return; }
    let live = true;
    client.entries.get(value).then((e) => live && setTitle(e.title || e.slug), () => live && setTitle("(missing entry)"));
    return () => { live = false; };
  }, [client, value]);
  return (
    <div className="gp-field">
      <span className="gp-label" id={`${id}-label`}>Parent</span>
      <p className="gp-help" id={`${id}-current`}>{value ? title || "Loading…" : "None (top level)"}</p>
      <div className="gp-actions">
        <button id={id} type="button" className="gp-button" aria-labelledby={`${id} ${id}-label`}
          aria-describedby={[`${id}-current`, error ? `${id}-error` : ""].filter(Boolean).join(" ")}
          aria-invalid={error ? true : undefined} onClick={() => setOpen(true)}>
          {value ? "Change parent" : "Choose parent"}
        </button>
        {value && <button type="button" className="gp-button" onClick={() => onChange("")}>Clear parent</button>}
      </div>
      {error && <p id={`${id}-error`} className="gp-error">{error}</p>}
      <EntryPicker open={open} type={type} onClose={(e) => { setOpen(false); if (e && e.id !== self) onChange(e.id); }} />
    </div>
  );
}

/** Checkboxes for a term kind: categories as a tree by parent, tags flat. */
function TermBoxes({ legend, terms, value, onChange, tree }: {
  legend: string; terms: Term[]; value: string[]; onChange(v: string[]): void; tree?: boolean;
}) {
  const prefix = useId();
  const chosen = new Set(value);
  const toggle = (id: string, on: boolean) => onChange(on ? [...value, id] : value.filter((v) => v !== id));
  const children = (parent: string) => terms.filter((t) => (tree ? t.parent_id : "") === parent
    || (tree && parent === "" && t.parent_id !== "" && !terms.some((p) => p.id === t.parent_id)));
  const render = (parent: string): ReactNode => {
    const level = children(parent);
    if (level.length === 0) return null;
    return (
      <ul className="gp-terms">
        {level.map((t) => (
          <li key={t.id}>
            <span className="gp-field--inline">
              <input id={`${prefix}-${t.id}`} type="checkbox" className="gp-checkbox" checked={chosen.has(t.id)}
                onChange={(e) => toggle(t.id, e.target.checked)} />
              <label htmlFor={`${prefix}-${t.id}`}>{t.name}</label>
            </span>
            {tree && render(t.id)}
          </li>
        ))}
      </ul>
    );
  };
  return (
    <fieldset className="gp-panel gp-panel--terms">
      <legend className="gp-panel__title">{legend}</legend>
      {terms.length === 0 ? <p className="gp-help">No {legend.toLowerCase()} yet.</p> : render("")}
    </fieldset>
  );
}

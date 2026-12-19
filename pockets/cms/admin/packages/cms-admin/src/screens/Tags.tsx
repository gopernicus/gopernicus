// The tags: add one by name, rename it, edit its slug (which moves its public
// URL), delete it. One row edits at a time, in place; focus returns to the
// row's Edit button when the edit ends.

import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import type { Term } from "@gopernicus/cms-client";
import { Confirm, formMessage, useKit } from "@gopernicus/cms-admin-kit";
import { statusOf } from "../boot.ts";
import { ScreenTitle, SessionEnded, useAdmin } from "../context.tsx";

/** What a refused tag write shows, in place. */
function refusal(err: unknown, action: string): ReactNode {
  const s = statusOf(err);
  if (s === 401) return <SessionEnded />;
  if (s === 409) return "Another tag already uses that slug.";
  if (s === 403) return `You can't ${action}: ${formMessage(err)}`;
  return `Couldn't ${action}: ${formMessage(err)}`;
}

/** Sorts tags by name, as the server lists them. */
function byName(tags: Term[]): Term[] {
  return [...tags].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
}

export function Tags() {
  const { client } = useAdmin();
  const { announce } = useKit();
  const [tags, setTags] = useState<Term[] | null>(null);
  const [loadError, setLoadError] = useState<{ title: string; message: ReactNode } | null>(null);
  const [editing, setEditing] = useState("");
  const [deleting, setDeleting] = useState<Term | null>(null);
  const [rowError, setRowError] = useState<{ id: string; message: ReactNode } | null>(null);
  const heading = useRef<HTMLDivElement>(null);
  /** The row whose Edit button takes focus after the next render. */
  const refocus = useRef("");

  useEffect(() => {
    let live = true;
    client.terms.list().then(
      (page) => live && setTags(page.items),
      (err: unknown) => {
        if (!live) return;
        const s = statusOf(err);
        setLoadError(s === 403 ? { title: "You don't have access", message: formMessage(err) }
          : { title: "Couldn't load the tags", message: s === 401 ? <SessionEnded /> : formMessage(err) });
      },
    );
    return () => { live = false; };
  }, [client]);

  useEffect(() => {
    if (!refocus.current) return;
    document.getElementById(`gp-tag-edit-${refocus.current}`)?.focus();
    refocus.current = "";
  });

  async function onDelete(t: Term) {
    setRowError(null);
    try {
      await client.terms.remove(t.id);
      setTags((cur) => (cur ?? []).filter((x) => x.id !== t.id));
      if (editing === t.id) setEditing("");
      announce(`Tag ${t.name} deleted.`);
      // The row and its buttons are gone: focus the screen's heading.
      heading.current?.querySelector<HTMLElement>("h1")?.focus();
    } catch (err) {
      setRowError({ id: t.id, message: refusal(err, "delete the tag") });
    }
  }

  if (loadError) {
    return (
      <>
        <ScreenTitle>{loadError.title}</ScreenTitle>
        <p className="gp-error" role="alert">{loadError.message}</p>
      </>
    );
  }
  return (
    <>
      <div ref={heading}><ScreenTitle>Tags</ScreenTitle></div>
      <AddTag onAdded={(t) => setTags((cur) => byName([...(cur ?? []), t]))} />
      {tags === null && <p>Loading…</p>}
      {tags !== null && tags.length === 0 && <p>No tags yet.</p>}
      {tags !== null && tags.length > 0 && (
        <ul className="gp-tags" aria-label="Tags">
          {tags.map((t) => (
            <li key={t.id} className="gp-tags__row">
              {editing === t.id ? (
                <EditTag tag={t}
                  onDone={(updated) => {
                    if (updated) setTags((cur) => byName((cur ?? []).map((x) => (x.id === updated.id ? updated : x))));
                    refocus.current = t.id;
                    setEditing("");
                  }} />
              ) : (
                <>
                  <span className="gp-tags__name">{t.name}</span>
                  <code className="gp-tags__slug">{t.slug}</code>
                  <span className="gp-tags__actions">
                    <button id={`gp-tag-edit-${t.id}`} type="button" className="gp-button" aria-label={`Edit ${t.name}`}
                      onClick={() => { setRowError(null); setEditing(t.id); }}>Edit</button>
                    <button type="button" className="gp-button gp-button--danger" aria-label={`Delete ${t.name}`}
                      onClick={() => { setRowError(null); setDeleting(t); }}>Delete</button>
                  </span>
                  {rowError?.id === t.id && <p className="gp-error gp-tags__error" role="alert">{rowError.message}</p>}
                </>
              )}
            </li>
          ))}
        </ul>
      )}
      <Confirm
        open={deleting !== null} title={`Delete the tag “${deleting?.name ?? ""}”?`}
        message="The tag is removed from every entry that has it, and its public page stops working. This can't be undone."
        confirmLabel="Delete tag"
        onClose={(ok) => {
          const t = deleting;
          setDeleting(null);
          if (ok && t) void onDelete(t);
          else if (t) refocus.current = t.id;
        }}
      />
    </>
  );
}

/** The form that adds a tag by name; its slug comes from the name. */
function AddTag({ onAdded }: { onAdded(t: Term): void }) {
  const { client } = useAdmin();
  const { announce } = useKit();
  const [name, setName] = useState("");
  const [error, setError] = useState<ReactNode>("");
  const [busy, setBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const id = useId();

  async function add() {
    if (busy) return;
    if (!name.trim()) {
      setError("Enter a tag name.");
      input.current?.focus();
      return;
    }
    setBusy(true);
    setError("");
    try {
      const t = await client.terms.create({ name: name.trim() });
      onAdded(t);
      setName("");
      announce(`Tag ${t.name} added.`);
    } catch (err) {
      setError(refusal(err, "add the tag"));
    } finally {
      setBusy(false);
      input.current?.focus();
    }
  }

  return (
    <form className="gp-tags__add" noValidate aria-label="Add a tag" onSubmit={(e) => { e.preventDefault(); void add(); }}>
      <div className="gp-field">
        <label htmlFor={`${id}-name`}>New tag</label>
        <p id={`${id}-help`} className="gp-help">The slug in the tag's public URL is made from the name.</p>
        <div className="gp-tags__add-row">
          <input ref={input} id={`${id}-name`} type="text" className="gp-input" autoComplete="off"
            aria-invalid={error ? true : undefined} aria-describedby={[`${id}-help`, error ? `${id}-error` : ""].filter(Boolean).join(" ")}
            value={name} onChange={(e) => { setName(e.target.value); setError(""); }} />
          <button type="submit" className="gp-button gp-button--primary" aria-busy={busy}>Add tag</button>
        </div>
        {error && <p id={`${id}-error`} className="gp-error">{error}</p>}
      </div>
    </form>
  );
}

/** One tag's name and slug, edited in place. onDone(null) cancels. */
function EditTag({ tag, onDone }: { tag: Term; onDone(updated: Term | null): void }) {
  const { client } = useAdmin();
  const { announce } = useKit();
  const [name, setName] = useState(tag.name);
  const [slug, setSlug] = useState(tag.slug);
  const [error, setError] = useState<ReactNode>("");
  const [busy, setBusy] = useState(false);
  const nameInput = useRef<HTMLInputElement>(null);
  const id = useId();

  useEffect(() => { nameInput.current?.focus(); }, []);

  async function save() {
    if (busy) return;
    if (!name.trim()) {
      setError("Enter a tag name.");
      nameInput.current?.focus();
      return;
    }
    setBusy(true);
    setError("");
    try {
      const t = await client.terms.update(tag.id, { name: name.trim(), slug: slug.trim() });
      announce(t.slug !== tag.slug ? `Tag ${t.name} saved; its URL slug is now ${t.slug}.` : `Tag ${t.name} saved.`);
      onDone(t);
    } catch (err) {
      setBusy(false);
      setError(refusal(err, "save the tag"));
      nameInput.current?.focus();
    }
  }

  return (
    <form className="gp-tags__edit" noValidate aria-label={`Edit ${tag.name}`}
      onSubmit={(e) => { e.preventDefault(); void save(); }}
      onKeyDown={(e) => { if (e.key === "Escape") { e.preventDefault(); onDone(null); } }}>
      {error && <p id={`${id}-error`} className="gp-error" role="alert">{error}</p>}
      <div className="gp-field">
        <label htmlFor={`${id}-name`}>Name</label>
        <input ref={nameInput} id={`${id}-name`} type="text" className="gp-input" autoComplete="off" required
          aria-invalid={error ? true : undefined} aria-describedby={error ? `${id}-error` : undefined}
          value={name} onChange={(e) => setName(e.target.value)} />
      </div>
      <div className="gp-field">
        <label htmlFor={`${id}-slug`}>Slug</label>
        <p id={`${id}-slug-help`} className="gp-help">
          Part of the tag's public URL. Changing it moves the tag's page to a new URL, and the old one stops working.
        </p>
        <input id={`${id}-slug`} type="text" className="gp-input" autoComplete="off" spellCheck={false}
          aria-describedby={`${id}-slug-help`} value={slug} onChange={(e) => setSlug(e.target.value)} />
      </div>
      <div className="gp-actions">
        <button type="submit" className="gp-button gp-button--primary" aria-busy={busy}>Save tag</button>
        <button type="button" className="gp-button" onClick={() => onDone(null)}>Cancel</button>
      </div>
    </form>
  );
}

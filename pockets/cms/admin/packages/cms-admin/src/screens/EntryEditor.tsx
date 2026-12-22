// The entry editor: the spine (title, slug, body, excerpt) and the type's
// fields in the main column; status, publishing, template, hierarchy and
// terms in the sidebar. With the working copy on, edits autosave as the
// draft (AutosaveScheduler decides when), each save conditional on the draft
// token this tab holds; a save lost to another tab or editor opens the stale
// dialog. Publish, Discard and Load the latest run on the same chain as the
// saves. Without the working copy, Save (or Update) writes the entry and
// Publish saves first. A refused write's field errors land on their editors;
// an explicit action (Publish, Save) also moves focus to the first, autosave
// never does. Preview opens a full-viewport dialog of the saved draft, after
// any pending autosave lands.

import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from "react";
import type { Entry, Field, Term } from "@gopernicus/cms-client";
import { CloseButton, Confirm, EntryPicker, FieldEditor, FieldList, Modal, fieldAt, formMessage, useKit } from "@gopernicus/cms-admin-kit";
import { AutosaveScheduler, autosaveText, retryable, type AutosaveKind, type Phase, type SaveOutcome } from "../autosave.ts";
import { statusOf } from "../boot.ts";
import { editableType, ScreenTitle, SessionEnded, useAdmin } from "../context.tsx";
import {
  adoptSaved, clearFieldErrors, formFromEntry, inputFromForm, renderedSpine, routeErrors, sameForm, titleSlug, unsavedValues,
  type EntryForm, type RoutedErrors, type SpineField, type UnsavedValue,
} from "../entryForm.ts";
import { useLeaveGuard, useRouter, type Settled } from "../router.tsx";
import { routePath } from "../routes.ts";
import { formatTime, statusLabel } from "./format.ts";

const bodyField: Field = { key: "body", label: "Body", kind: "richtext", required: false };
const noErrors: RoutedErrors = { spine: {}, fields: {}, form: [] };
/** The state line while an edit waits out the autosave delay: shown quietly, never announced. */
const UNSAVED = "Unsaved changes";

type Busy = "" | "save" | "publish" | "unpublish" | "delete" | "discard" | "reload" | "preview";

interface Loaded {
  entry: Entry;
  /** The values the server last confirmed; the form is dirty when it differs. */
  saved: EntryForm;
  /**
   * The form as the last save left it (adoptSaved's echo). The server may
   * store a body or field value differently from what it was sent, so a form
   * equal to either is not dirty, and autosave never loops on a value it
   * cannot change.
   */
  echo: EntryForm | null;
  tags: Term[];
}

interface Initial {
  entry: Entry;
  form: EntryForm;
  token: string;
  tags: Term[];
}

/** Reports whether form holds values the server does not have. */
function unsaved(form: EntryForm, l: Loaded): boolean {
  return !sameForm(form, l.saved) && !(l.echo !== null && sameForm(form, l.echo));
}

/** A refused write's API error code, read structurally like statusOf. */
function codeOf(err: unknown): string | undefined {
  if (err instanceof Error && err.name === "CmsApiError") {
    const c = (err as Error & { code?: unknown }).code;
    if (typeof c === "string") return c;
  }
  return undefined;
}

export function EntryEditor({ type, id }: { type: string; id: string }) {
  const { client, schema, setNotice, previewBase, createdSlug, setCreatedSlug } = useAdmin();
  const { announce } = useKit();
  const { navigate, href } = useRouter();
  const ct = editableType(schema, type)!;
  const singular = (ct.singular || ct.slug).toLowerCase();
  const workingCopy = schema.capabilities.working_copy;
  const canPreview = schema.capabilities.preview;
  const staleTitle = `This ${singular} changed in another tab or by another editor.`;

  const [loaded, setLoaded] = useState<Loaded | null>(null);
  const [loadError, setLoadError] = useState<{ title: string; message: string } | null>(null);
  const [form, setForm] = useState<EntryForm | null>(null);
  const [busy, setBusy] = useState<Busy>("");
  const [errors, setErrors] = useState<RoutedErrors>(noErrors);
  const [formError, setFormError] = useState("");
  const [sessionEnded, setSessionEnded] = useState(false);
  const [state, setState] = useState("");
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [confirmDiscard, setConfirmDiscard] = useState(false);
  const [focusErrors, setFocusErrors] = useState(0);
  const [phase, setPhase] = useState<Phase>("idle");
  const [staleValues, setStaleValues] = useState<UnsavedValue[]>([]);
  const [staleOpen, setStaleOpen] = useState(false);
  const [previewOpen, setPreviewOpen] = useState(false);
  const [previewRev, setPreviewRev] = useState(0);
  /** Bumped when a reload replaces the form, so editors that hold their own state (rich text) start over. */
  const [formRev, setFormRev] = useState(0);
  const formRef = useRef<HTMLFormElement>(null);
  const previewButton = useRef<HTMLButtonElement>(null);
  /** The state line when the preview opened; the status region is inert behind the dialog. */
  const previewFrom = useRef<string | null>(null);
  /** The slug the server moved this just-created entry to, said by the slug field until it changes. */
  const [assignedSlug] = useState(() => (createdSlug?.id === id ? createdSlug : null));
  useEffect(() => {
    if (createdSlug) setCreatedSlug(null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // What the scheduler and the save chain read: always the latest render's
  // values, never a stale closure's.
  const latest = useRef<{ form: EntryForm | null; loaded: Loaded | null }>({ form: null, loaded: null });
  latest.current.form = form;
  /** The draft token this tab holds: the draft's updated_at, "" for none. */
  const token = useRef("");
  /** Autosave and the actions on its chain; null without the working copy or once unmounted. */
  const sched = useRef<AutosaveScheduler | null>(null);
  /** False once the screen is gone: no outcome touches state or speaks after that. */
  const mounted = useRef(false);
  /** The last autosave state announced; only a change is announced. */
  const announced = useRef<AutosaveKind | "">("");
  /** The first load, shared by StrictMode's second effect run so the entry and draft are fetched once. */
  const initial = useRef<Promise<Initial> | null>(null);
  // The save the scheduler calls: the latest render's writeDraft.
  const write = useRef(writeDraft);
  write.current = writeDraft;

  const commit = (l: Loaded) => {
    latest.current.loaded = l;
    setLoaded(l);
  };

  useEffect(() => {
    let live = true;
    // The token comes from GET draft (null, a 404, means none), never from
    // the entry's updated_at.
    initial.current ??= Promise.all([
      client.entries.get(id), client.terms.list(),
      workingCopy ? client.drafts.get(id) : Promise.resolve(null),
    ]).then(([entry, tags, draft]) => ({
      entry, form: formFromEntry(entry, draft), token: draft?.updated_at ?? "", tags: tags.items,
    }));
    initial.current.then((i) => {
      if (!live) return;
      token.current = i.token;
      commit({ entry: i.entry, saved: i.form, echo: null, tags: i.tags });
      setForm(i.form);
    }, (err: unknown) => {
      if (!live) return;
      const s = statusOf(err);
      setLoadError(s === 404 ? { title: "Entry not found", message: `There is no ${singular} with this ID. It may have been deleted.` }
        : s === 403 ? { title: "You don't have access", message: formMessage(err) }
        : { title: `Couldn't load the ${singular}`, message: formMessage(err) });
    });
    return () => { live = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [client, id, workingCopy, singular]);

  // The scheduler lives as long as the screen. Leaving makes one last save
  // of what is pending; if that fails, the next screen says so.
  useEffect(() => {
    mounted.current = true;
    if (!workingCopy) return () => { mounted.current = false; };
    const s = new AutosaveScheduler({
      save: (explicit) => write.current(explicit),
      isDirty: () => {
        const { form: f, loaded: l } = latest.current;
        return !!f && !!l && unsaved(f, l);
      },
      onPhase: (p) => { if (mounted.current) setPhase(p); },
    });
    sched.current = s;
    const onHide = () => { if (document.visibilityState === "hidden") void s.flush(); };
    document.addEventListener("visibilitychange", onHide);
    return () => {
      mounted.current = false;
      sched.current = null;
      document.removeEventListener("visibilitychange", onHide);
      void s.leave().then((out) => {
        if (out === "clean") return;
        const title = latest.current.form?.title || latest.current.loaded?.saved.title || `Untitled ${singular}`;
        const msg = `Your last changes to “${title}” weren't saved. Open it to review.`;
        setNotice(msg);
        announce(msg);
      });
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [workingCopy]);

  const dirty = !!form && !!loaded && unsaved(form, loaded);

  // Each edit tells the scheduler; it decides whether a save may be
  // scheduled now (not while one is in flight, retrying, stale or during
  // publish, discard or a reload).
  useEffect(() => {
    if (dirty) sched.current?.edited();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [form]);

  // In-app navigation first saves what is pending, and asks only when that
  // could not save; a stale editor stays, its dialog says why. Back, forward,
  // reload and close cannot wait for a save: they ask while edits are at
  // risk (failing or stale), and the browser's own prompt guards a reload or
  // close while anything is unsaved.
  const settle = useCallback(async (): Promise<Settled> => {
    const s = sched.current;
    if (!s) return "leave";
    const out = await s.settle();
    return out === "clean" ? "leave" : out === "stale" ? "stay" : "ask";
  }, []);
  useLeaveGuard(workingCopy ? dirty && (phase === "retrying" || phase === "failed" || phase === "stale") : dirty,
    undefined, workingCopy ? settle : undefined);
  useEffect(() => {
    if (!workingCopy || !dirty) return;
    const onUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = "";
    };
    window.addEventListener("beforeunload", onUnload);
    return () => window.removeEventListener("beforeunload", onUnload);
  }, [workingCopy, dirty]);

  // After a refused explicit write, move focus to the first field that shows an error.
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

  /**
   * One conditional draft write of the latest form; the scheduler calls it
   * only while the form holds unsaved values. explicit (Publish, Enter in a
   * field) lets a refusal move focus.
   */
  async function writeDraft(explicit: boolean): Promise<SaveOutcome> {
    const { form: sent, loaded: l } = latest.current;
    if (!sent || !l) return "saved";
    try {
      const d = await client.drafts.save(id, inputFromForm(sent, ct), token.current || undefined);
      token.current = d.updated_at;
      if (!mounted.current) return "saved";
      const cur = latest.current.loaded!;
      const saved = formFromEntry(cur.entry, d);
      const adopted = adoptSaved(sent, saved, latest.current.form ?? sent);
      if (adopted.form !== latest.current.form) {
        latest.current.form = adopted.form;
        setForm(adopted.form);
      }
      commit({ ...cur, entry: { ...cur.entry, has_draft: true }, saved, echo: adopted.echo });
      setErrors(noErrors);
      setFormError("");
      setSessionEnded(false);
      const msg = autosaveText("saved", formatTime(new Date()), cur.entry.status === "published")
        + (adopted.adjusted ? ". Some values were adjusted when saved." : "");
      setState(msg);
      if (announced.current !== "saved" || adopted.adjusted) announce(msg);
      announced.current = "saved";
      setPreviewRev((n) => n + 1);
      return "saved";
    } catch (err) {
      if (!mounted.current) return statusOf(err) === 409 && codeOf(err) === "stale" ? "stale" : retryable(statusOf(err)) ? "retry" : "refused";
      const s = statusOf(err);
      if (s === 409 && codeOf(err) === "stale") {
        showStale();
        return "stale";
      }
      if (!retryable(s)) {
        announced.current = "";
        refused(err, "save", undefined, explicit);
        return "refused";
      }
      setSessionEnded(s === 401);
      setFormError("");
      if (announced.current !== "retrying") announce(autosaveText("retrying", ""));
      announced.current = "retrying";
      return "retry";
    }
  }

  /** Shows the stale dialog with this tab's unsaved values; the scheduler already stopped saving. */
  function showStale() {
    const { form: f, loaded: l } = latest.current;
    const names = new Map((l?.tags ?? []).map((t) => [t.id, t.name]));
    setStaleValues(f && l ? unsavedValues(f, l.saved, ct, (tid) => names.get(tid) ?? tid) : []);
    setStaleOpen(true);
    setState("");
    announced.current = "";
  }

  /** Reloads the entry and its draft (and the token) into a clean form. */
  async function reload(): Promise<void> {
    const [entry, draft] = await Promise.all([client.entries.get(id), workingCopy ? client.drafts.get(id) : Promise.resolve(null)]);
    token.current = draft?.updated_at ?? "";
    const f = formFromEntry(entry, draft);
    commit({ ...latest.current.loaded!, entry, saved: f, echo: null });
    latest.current.form = f;
    setForm(f);
    setFormRev((n) => n + 1);
  }

  /** Runs an action on the save chain (after any save in flight, autosave held off) when there is one. */
  function onChain(work: (saveFirst: () => Promise<void>) => Promise<void>): Promise<void> {
    const s = sched.current;
    return s ? s.exclusive(work) : work(async () => {});
  }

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
   * Shows a refused write: a stale token opens the stale dialog; field
   * errors land on their editors, the rest at form level. lead opens each
   * message ("Couldn't save"). focus (an explicit action) moves focus to the
   * first field in error; otherwise (autosave) the message is announced and
   * focus stays where the editor is typing. A 401 keeps the screen and its
   * edits, and says so in place.
   */
  function refused(err: unknown, action: string, lead = `Couldn't ${action}`, focus = true) {
    const s = statusOf(err);
    if (s === 409 && codeOf(err) === "stale") {
      sched.current?.markStale();
      showStale();
      return;
    }
    setSessionEnded(s === 401);
    const fields = (err as { fields?: { field: string; message: string; code?: string }[] }).fields ?? [];
    if (fields.length > 0) {
      const routed = routeErrors(fields, (path) => {
        const f = fieldAt(path, ct.fields, latest.current.form!.fields, schema.blocks);
        return f && (f.label || f.key);
      }, renderedSpine(ct));
      setErrors(routed);
      const placed = fields.length - routed.form.length;
      const msg = placed ? `${lead}: fix the highlighted ${placed === 1 ? "field" : "fields"}.` : routed.form.length ? `${lead}.` : "";
      setFormError(routed.form.length ? `${lead}: ${routed.form.join("\n")}` : "");
      setState(msg);
      if (placed && focus) setFocusErrors((n) => n + 1);
      else if (msg && !routed.form.length) announce(msg);
      return;
    }
    setErrors(noErrors);
    setState(lead === `Couldn't ${action}` ? "" : `${lead}.`);
    if (s === 401) setFormError("");
    else if (s === 403) setFormError(`You don't have permission to ${action} this ${singular}: ${formMessage(err)}`);
    else if (s === 409) setFormError(`${lead}: ${formMessage(err)}. Another entry may already use this slug.`);
    else setFormError(`${lead}: ${formMessage(err)}`);
  }

  /** Writes the form to the entry (working copy off); true when it was saved. */
  async function save(action = "save"): Promise<boolean> {
    const sent = form!;
    try {
      const e = await client.entries.update(id, { ...inputFromForm(sent, ct), status: loaded!.entry.status });
      const cur = latest.current.loaded!;
      commit({ ...cur, entry: e, saved: formFromEntry(e, null), echo: sent });
      setErrors(noErrors);
      setFormError("");
      setSessionEnded(false);
      setPreviewRev((n) => n + 1);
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
      if (mounted.current) setBusy("");
    }
  }

  const stale = phase === "stale";
  // Without a working copy, saving a published entry changes the live page.
  const liveUpdate = !workingCopy && entry.status === "published";
  const onSave = () => run("save", async () => {
    if (await save(liveUpdate ? "update" : "save")) {
      const msg = liveUpdate ? `Updated the live page at ${formatTime(new Date())}.` : `Saved at ${formatTime(new Date())}.`;
      setState(msg);
      announce(msg);
    }
  });

  const onPublish = () => {
    if (stale) {
      announce("Load the latest first.");
      return;
    }
    return run("publish", async () => {
      // With a working copy the edits are in the draft once saved, so a
      // refused publish keeps them either way.
      const savedFirst = workingCopy ? dirty || entry.has_draft : dirty;
      if (!workingCopy && savedFirst && !(await save("publish"))) return;
      await onChain(async (saveFirst) => {
        if (workingCopy) {
          await saveFirst();
          // A save that failed or went stale said why. An edit typed while it
          // was in flight is newer than the draft and autosaves after.
          const p = sched.current?.phase;
          if (p === "stale" || p === "failed" || p === "retrying") return;
        }
        // The draft being published is what the last save left (its echo):
        // an edit made from here on is newer, and autosaves as a new draft.
        const published = latest.current.loaded!.echo;
        try {
          const e = await client.entries.publish(id, workingCopy ? token.current || undefined : undefined);
          token.current = "";
          if (!mounted.current) return;
          commit({ ...latest.current.loaded!, entry: e, saved: formFromEntry(e, null), echo: published });
          setErrors(noErrors);
          setFormError("");
          setSessionEnded(false);
          setPreviewRev((n) => n + 1);
          const msg = `Published at ${formatTime(new Date())}.`;
          setState(msg);
          announce(msg);
          announced.current = "";
        } catch (err) {
          if (!mounted.current) return;
          refused(err, "publish", savedFirst ? `${workingCopy ? "Saved as a draft" : "Saved"}, but couldn't publish` : undefined);
        }
      });
    });
  };

  const onUnpublish = () => run("unpublish", async () => {
    try {
      const e = await client.entries.unpublish(id);
      commit({ ...latest.current.loaded!, entry: e });
      setPreviewRev((n) => n + 1);
      const msg = `Unpublished. The ${singular} is a draft and off the site.`;
      setState(msg);
      announce(msg);
    } catch (err) {
      refused(err, "unpublish");
    }
  });

  // A save in flight lands first (the chain), so the token is current.
  const onDiscard = () => run("discard", () => onChain(async () => {
    try {
      await client.drafts.discard(id, token.current || undefined);
    } catch (err) {
      refused(err, "discard the changes");
      return;
    }
    token.current = "";
    try {
      await reload();
    } catch (err) {
      setFormError(`Discarded the draft, but couldn't load the live ${singular}: ${formMessage(err)}. Reload the page.`);
      return;
    }
    sched.current?.reset();
    setErrors(noErrors);
    setFormError("");
    setPreviewRev((n) => n + 1);
    const msg = `Discarded the draft. The editor shows the live ${singular}.`;
    setState(msg);
    announce(msg);
    announced.current = "";
  }));

  const onLoadLatest = () => run("reload", () => onChain(async () => {
    try {
      await reload();
    } catch (err) {
      setFormError(`Couldn't load the latest version: ${formMessage(err)}`);
      return;
    }
    sched.current?.reset();
    setStaleOpen(false);
    setStaleValues([]);
    setErrors(noErrors);
    setFormError("");
    setSessionEnded(false);
    setPreviewRev((n) => n + 1);
    const msg = "Loaded the latest version.";
    setState(msg);
    announce(msg);
  }));

  const onDelete = () => run("delete", () => onChain(async () => {
    try {
      await client.entries.remove(id);
    } catch (err) {
      refused(err, "delete");
      return;
    }
    sched.current?.dispose();
    const msg = `Deleted “${loaded.saved.title || entry.slug}”.`;
    setNotice(msg);
    announce(msg);
    navigate(routePath({ name: "list", type }), { force: true });
  }));

  // A pending autosave lands first, so the dialog shows the latest draft. A
  // stale editor stays (its banner says why); a save that failed stays too,
  // with focus on the first field in error.
  const onPreview = () => run("preview", async () => {
    if (previewOpen) return;
    const out = sched.current ? await sched.current.settle() : "clean";
    if (!mounted.current || out === "stale") return;
    if (out === "unsaved") {
      setFocusErrors((n) => n + 1);
      return;
    }
    setPreviewOpen(true);
  });
  // The dialog hands focus back to what had it, but a click does not focus a
  // button in Safari, so there it would land on the main region; Preview takes
  // it back (a no-op where the browser already returned it). A save that
  // landed or failed while it was open went unheard, so it is said now.
  const onPreviewClosed = () => {
    setPreviewOpen(false);
    previewButton.current?.focus();
    if (stateText !== previewFrom.current && (announced.current === "saved" || phase === "retrying")) announce(stateText);
  };

  const spine = errors.spine;
  const published = entry.status === "published";
  const pendingDraft = published && workingCopy && entry.has_draft;
  // Published with no draft and nothing typed: the editor shows the live
  // page, so there is nothing to publish.
  const upToDate = published && workingCopy && !entry.has_draft && !dirty;
  const stateText = workingCopy && phase === "saving" ? autosaveText("saving", "")
    : workingCopy && phase === "retrying" ? autosaveText("retrying", "")
    : stale ? `Not saved: this ${singular} changed elsewhere.`
    : phase === "failed" && state ? state
    : dirty ? UNSAVED
    : state || (!workingCopy ? "" : upToDate ? "Live and up to date" : "Changes save automatically as a draft.");
  // The live page differs from what the editor shows: a saved draft, or edits not yet saved.
  const pendingChanges = workingCopy ? entry.has_draft || dirty : dirty;
  const heading = loaded.saved.title || `Untitled ${singular}`;
  if (previewOpen && previewFrom.current === null) previewFrom.current = stateText;
  if (!previewOpen) previewFrom.current = null;
  return (
    <>
      {header(heading, `Edit ${singular}: ${loaded.saved.title}`)}
      <form ref={formRef} className="gp-editor" noValidate aria-label={`Edit ${singular}`}
        onSubmit={(e) => { e.preventDefault(); void (workingCopy ? sched.current?.flush(true) : onSave()); }}>
        {stale && !staleOpen && (
          <div className="gp-editor__stale" role="alert">
            <p>{staleTitle} This tab's changes aren't being saved.</p>
            <div className="gp-actions">
              <button type="button" className="gp-button gp-button--primary" aria-busy={busy === "reload"} onClick={() => void onLoadLatest()}>Load the latest</button>
              {staleValues.length > 0 && <button type="button" className="gp-button" onClick={() => setStaleOpen(true)}>Show this tab's changes</button>}
            </div>
          </div>
        )}
        {(formError || sessionEnded) && (
          <p className="gp-error gp-editor__form-error" role="alert">{sessionEnded ? <SessionEnded /> : formError}</p>
        )}
        <div className="gp-editor__grid" key={formRev}>
          <div className="gp-editor__main">
            <SpineInput name="title" label="Title" required error={spine.title} value={form.title} onChange={(v) => set("title", v)} large />
            <SpineInput name="slug" label="Slug" error={spine.slug} value={form.slug} onChange={(v) => set("slug", v)}
              help="Part of the entry's public URL. Changing it moves the page to a new URL, and the old one stops working."
              note={assignedSlug && form.slug === assignedSlug.slug ? <>Saved as <code>{assignedSlug.slug}</code>: {assignedSlug.usedTypeSlug
                ? "the title does not produce an ASCII slug, so the content type was used."
                : "another entry or a site route already uses the title's slug."}</> : undefined} />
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
              {published && entry.url && (
                <p className="gp-editor__live">
                  <a href={entry.url} target="_blank" rel="noopener" aria-describedby={pendingChanges ? "gp-editor-live-note" : undefined}>
                    View on site<span className="gp-visually-hidden"> (opens in a new tab)</span>
                  </a>
                  {pendingChanges && (
                    <span id="gp-editor-live-note" className="gp-help">
                      {" "}{canPreview && workingCopy ? "The live page; preview shows your changes." : "The live page, without your unsaved changes."}
                    </span>
                  )}
                </p>
              )}
              <div className="gp-actions">
                {!workingCopy && (
                  <button type="submit" className={liveUpdate ? "gp-button gp-button--primary" : "gp-button"} aria-busy={busy === "save"}>
                    {liveUpdate ? "Update" : "Save"}
                  </button>
                )}
                {!liveUpdate && !upToDate && (
                  <button type="button" className="gp-button gp-button--primary" aria-busy={busy === "publish"}
                    aria-disabled={stale || undefined} aria-describedby={stale ? "gp-editor-state" : undefined} onClick={() => void onPublish()}>
                    {pendingDraft ? "Publish changes" : "Publish"}
                  </button>
                )}
                {published && (
                  <button type="button" className="gp-button" aria-busy={busy === "unpublish"} onClick={() => void onUnpublish()}>Unpublish</button>
                )}
                {pendingDraft && (
                  <button type="button" className="gp-button" aria-busy={busy === "discard"} onClick={() => setConfirmDiscard(true)}>Discard changes</button>
                )}
              </div>
              <p className={stateText === UNSAVED ? "gp-editor__state gp-editor__state--quiet" : "gp-editor__state"} id="gp-editor-state" data-testid="editor-state">{stateText}</p>
              <div className="gp-actions">
                {canPreview && (
                  <button ref={previewButton} type="button" className="gp-button" aria-busy={busy === "preview"} onClick={() => void onPreview()}>Preview</button>
                )}
                <button type="button" className="gp-button gp-button--danger" onClick={() => setConfirmDelete(true)}>Delete {singular}</button>
              </div>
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
            <TagBoxes tags={loaded.tags} value={form.term_ids} onChange={(v) => set("term_ids", v)}
              onCreated={(t) => { const l = latest.current.loaded; if (l) commit({ ...l, tags: byName([...l.tags, t]) }); }} />
          </div>
        </div>
      </form>
      <Modal open={previewOpen} title="Preview" className="gp-preview" onClose={onPreviewClosed}>
        <p className="gp-help gp-preview__note">{workingCopy ? "The saved draft, as the site would show it." : "The saved entry, as the site shows it."}</p>
        <div className="gp-actions gp-preview__actions">
          <button type="button" className="gp-button" onClick={() => setPreviewRev((n) => n + 1)}>Reload</button>
          <CloseButton value="" className="gp-button">Close</CloseButton>
        </div>
        {/* No scripts: the page renders with its styles and images, and cannot act as the admin. */}
        <iframe className="gp-preview__frame" title={`Preview of ${heading}`} sandbox="allow-same-origin"
          src={`${previewBase}/${encodeURIComponent(id)}?r=${previewRev}`} />
      </Modal>
      <Modal open={staleOpen} title={staleTitle} className="gp-stale"
        onClose={(v) => { setStaleOpen(false); if (v === "load") void onLoadLatest(); }}>
        <p>
          This tab's changes weren't saved, so nothing was overwritten. Load the latest version to keep editing
          {staleValues.length > 0 ? ", after copying anything below you want to keep." : "."}
        </p>
        {staleValues.length > 0 ? (
          <div className="gp-stale__values">
            {staleValues.map((v, i) => (
              <div className="gp-field" key={v.key}>
                <label htmlFor={`gp-stale-${i}`}>{v.label}</label>
                <textarea id={`gp-stale-${i}`} className="gp-input" readOnly value={v.value}
                  rows={Math.min(8, v.value.split("\n").length + 1)} data-autofocus={i === 0 ? "" : undefined} />
              </div>
            ))}
          </div>
        ) : (
          <p className="gp-help">This tab has no unsaved changes.</p>
        )}
        <div className="gp-dialog__actions">
          <CloseButton value="load" className="gp-button gp-button--primary" autoFocusOnOpen={staleValues.length === 0}>Load the latest</CloseButton>
        </div>
      </Modal>
      <Confirm
        open={confirmDiscard} title="Discard the draft changes?"
        message={`The draft is deleted, and the editor shows the live ${singular} again. The live page doesn't change. This can't be undone.`}
        confirmLabel="Discard changes"
        onClose={(ok) => { setConfirmDiscard(false); if (ok) void onDiscard(); }}
      />
      <Confirm
        open={confirmDelete} title={`Delete “${loaded.saved.title || entry.slug}”?`}
        message={`The ${singular} is removed from the site and the admin. This can't be undone.`} confirmLabel={`Delete ${singular}`}
        onClose={(ok) => { setConfirmDelete(false); if (ok) void onDelete(); }}
      />
    </>
  );
}


/** A spine text input with its label, help and error. */
function SpineInput({ name, label, value, onChange, error, help, note, required, multiline, large, number }: {
  name: SpineField; label: string; value: string; onChange(v: string): void; error: string | undefined;
  help?: string; note?: ReactNode; required?: boolean; multiline?: boolean; large?: boolean; number?: boolean;
}) {
  const id = `gp-entry-${name}`;
  const describedBy = [help ? `${id}-help` : "", note ? `${id}-note` : "", error ? `${id}-error` : ""].filter(Boolean).join(" ") || undefined;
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
      {note && <p id={`${id}-note`} className="gp-help">{note}</p>}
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

/** Sorts tags by name, as the server lists them. */
function byName(tags: Term[]): Term[] {
  return [...tags].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
}

/**
 * The tag checkboxes, and "Add tag", which creates a tag in place and ticks
 * it. A name that matches a tag already listed ticks that tag instead. The
 * box sits inside the editor's form, so Enter in it adds the tag rather than
 * submitting the form, and never while an IME is composing.
 */
function TagBoxes({ tags, value, onChange, onCreated }: {
  tags: Term[]; value: string[]; onChange(v: string[]): void; onCreated(t: Term): void;
}) {
  const { client } = useAdmin();
  const { announce } = useKit();
  const prefix = useId();
  const [name, setName] = useState("");
  const [error, setError] = useState<ReactNode>("");
  const [busy, setBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const chosen = new Set(value);
  const toggle = (id: string, on: boolean) => onChange(on ? [...value, id] : value.filter((v) => v !== id));
  const tick = (id: string) => { if (!chosen.has(id)) onChange([...value, id]); };

  async function add() {
    if (busy) return;
    const n = name.trim();
    if (!n) {
      setError("Enter a tag name.");
      input.current?.focus();
      return;
    }
    const slug = titleSlug(n);
    const existing = tags.find((t) => t.name.toLowerCase() === n.toLowerCase() || (slug !== "" && t.slug === slug));
    if (existing) {
      tick(existing.id);
      setName("");
      setError("");
      announce(`Tag ${existing.name} ticked.`);
      return;
    }
    setBusy(true);
    setError("");
    try {
      const t = await client.terms.create({ name: n });
      onCreated(t);
      tick(t.id);
      setName("");
      announce(`Tag ${t.name} added.`);
    } catch (err) {
      const s = statusOf(err);
      setError(s === 401 ? <SessionEnded /> : s === 403 ? `You can't add tags: ${formMessage(err)}` : `Couldn't add the tag: ${formMessage(err)}`);
      input.current?.focus();
    } finally {
      setBusy(false);
    }
  }

  const errorId = `${prefix}-add-error`;
  return (
    <fieldset className="gp-panel gp-panel--terms">
      <legend className="gp-panel__title">Tags</legend>
      {tags.length === 0 ? <p className="gp-help">No tags yet.</p> : (
        <ul className="gp-terms">
          {tags.map((t) => (
            <li key={t.id}>
              <span className="gp-field--inline">
                <input id={`${prefix}-${t.id}`} type="checkbox" className="gp-checkbox" checked={chosen.has(t.id)}
                  onChange={(e) => toggle(t.id, e.target.checked)} />
                <label htmlFor={`${prefix}-${t.id}`}>{t.name}</label>
              </span>
            </li>
          ))}
        </ul>
      )}
      <div className="gp-field gp-terms__add">
        <label htmlFor={`${prefix}-add`}>New tag</label>
        <div className="gp-terms__add-row">
          <input ref={input} id={`${prefix}-add`} type="text" className="gp-input" autoComplete="off" enterKeyHint="done"
            aria-invalid={error ? true : undefined} aria-describedby={error ? errorId : undefined} value={name}
            onChange={(e) => { setName(e.target.value); setError(""); }}
            onKeyDown={(e) => {
              if (e.key !== "Enter") return;
              // Enter would submit the editor's form; it adds the tag instead.
              e.preventDefault();
              if (e.nativeEvent.isComposing || e.keyCode === 229) return;
              void add();
            }} />
          <button type="button" className="gp-button" aria-busy={busy} onClick={() => void add()}>Add tag</button>
        </div>
        {error && <p id={errorId} className="gp-error">{error}</p>}
      </div>
    </fieldset>
  );
}

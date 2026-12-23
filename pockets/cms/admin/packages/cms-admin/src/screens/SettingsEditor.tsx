// The settings screen of a singleton type: the type's fields only. Before the
// entry exists, its first action, Publish, creates it published; after that
// it runs on the draft lifecycle (autosave, Publish changes, Discard), so a
// second tab's edit raises the stale dialog. There is no preview: a singleton
// has no page of its own. Without the working copy, Save writes it live.

import { useEffect, useRef, useState } from "react";
import type { ContentType, Draft, Entry, JsonValue } from "@gopernicus/cms-client";
import { Confirm, FieldList, fieldAt, formMessage, useKit } from "@gopernicus/cms-admin-kit";
import { autosaveText } from "../autosave.ts";
import { statusOf } from "../boot.ts";
import { ScreenTitle, SessionEnded, settingsType, useAdmin } from "../context.tsx";
import { clearFieldErrors, routeErrors, unsavedValues, type EntryForm } from "../entryForm.ts";
import { useLeaveGuard } from "../router.tsx";
import { codeOf, focusFirstError, useDraftLifecycle } from "../useDraftLifecycle.ts";
import { formatTime } from "./format.ts";
import { StaleBanner, StaleDialog } from "./Stale.tsx";

/** The state line while an edit waits out the autosave delay: shown quietly, never announced. */
const UNSAVED = "Unsaved changes";
const NOTE = "Changes show on every page of the site once published.";
const NOTE_LIVE = "Changes show on every page of the site once saved.";

/** What the refusals call the thing being edited. */
const NOUN = "these settings";

/** A form holding only fields, for listing a create form's values in the stale dialog. */
function fieldsForm(fields: Record<string, JsonValue>): EntryForm {
  return { title: "", slug: "", excerpt: "", body: undefined, author: "", template: "", parent_id: "", menu_order: 0, fields, term_ids: [] };
}

/** The loaded singleton (created: the state line its first save left), or absent before it is first saved. */
type Found = { entry: Entry; draft: Draft | null; created?: string } | "absent";

export function SettingsEditor({ type }: { type: string }) {
  const { client, schema } = useAdmin();
  const ct = settingsType(schema, type)!;
  const workingCopy = schema.capabilities.working_copy;
  const [found, setFound] = useState<Found | null>(null);
  const [loadError, setLoadError] = useState<{ err: unknown } | null>(null);
  const [attempt, setAttempt] = useState(0);
  /** The load, shared by StrictMode's second effect run so it is fetched once per attempt. */
  const loading = useRef<{ attempt: number; p: Promise<Found> } | null>(null);

  useEffect(() => {
    let live = true;
    if (loading.current?.attempt !== attempt) {
      loading.current = {
        attempt,
        p: client.singletons.get(type).then(
          async (entry) => ({ entry, draft: workingCopy ? await client.drafts.get(entry.id) : null }),
          (err: unknown) => { if (statusOf(err) === 404) return "absent" as const; throw err; },
        ),
      };
    }
    loading.current.p.then((f) => { if (live) setFound(f); }, (err: unknown) => { if (live) setLoadError({ err }); });
    return () => { live = false; };
  }, [client, type, workingCopy, attempt]);

  // One heading for every state, so the focus it takes on arrival survives
  // the load and the first Publish.
  const title = ct.singular || ct.slug;
  const denied = !!loadError && statusOf(loadError.err) === 403;
  return (
    <>
      <div className="gp-admin__heading">
        <ScreenTitle>{denied ? "You don't have access" : title}</ScreenTitle>
      </div>
      {loadError ? (
        <p>{denied ? formMessage(loadError.err) : `Couldn't load the ${title.toLowerCase()}: ${formMessage(loadError.err)}`}</p>
      ) : found === null ? (
        <p>Loading…</p>
      ) : found === "absent" ? (
        <SettingsCreate ct={ct} onCreated={(entry, created) => setFound({ entry, draft: null, created })}
          onReload={() => { setFound(null); setAttempt((n) => n + 1); }} />
      ) : (
        <SettingsForm key={found.entry.id} ct={ct} entry={found.entry} draft={found.draft} created={found.created ?? ""} />
      )}
    </>
  );
}

/** Before the entry exists: the fields, and Publish (Save without a working copy), which creates it published. */
function SettingsCreate({ ct, onCreated, onReload }: { ct: ContentType; onCreated(e: Entry, created: string): void; onReload(): void }) {
  const { client, schema } = useAdmin();
  const { announce } = useKit();
  const workingCopy = schema.capabilities.working_copy;
  const action = workingCopy ? "Publish" : "Save";
  const [fields, setFields] = useState<Record<string, JsonValue>>({});
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState("");
  const [sessionEnded, setSessionEnded] = useState(false);
  /** Set once another tab or editor created the entry first: this tab's values, to copy before Load the latest. */
  const [taken, setTaken] = useState<ReturnType<typeof unsavedValues> | null>(null);
  const [takenOpen, setTakenOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [focusErrors, setFocusErrors] = useState(0);
  const formRef = useRef<HTMLFormElement>(null);
  const takenTitle = `The ${(ct.singular || ct.slug).toLowerCase()} were published in another tab or by another editor.`;
  useLeaveGuard(Object.keys(fields).length > 0 && !busy);

  useEffect(() => {
    if (focusErrors === 0) return;
    focusFirstError(formRef.current);
  }, [focusErrors]);

  const setField = (key: string, value: JsonValue | undefined) => {
    setFields((f) => {
      const next = { ...f };
      if (value === undefined) delete next[key];
      else next[key] = value;
      return next;
    });
    setErrors((e) => clearFieldErrors(e, key));
  };

  async function create() {
    if (busy || taken) return;
    setBusy(true);
    setFormError("");
    setSessionEnded(false);
    try {
      const e = await client.singletons.save(ct.slug, { title: "", fields, status: "published" });
      const msg = workingCopy ? `Published at ${formatTime(new Date())}.` : `Saved at ${formatTime(new Date())}.`;
      announce(msg);
      onCreated(e, msg);
    } catch (err) {
      setBusy(false);
      const s = statusOf(err);
      const refused = (err as { fields?: { field: string; message: string }[] }).fields ?? [];
      if (s === 401) {
        setSessionEnded(true);
      } else if (s === 409 && codeOf(err) === "already_exists") {
        // Another tab or editor created it first: nothing was overwritten, and
        // this tab's values show for copying before Load the latest.
        setTaken(unsavedValues(fieldsForm(fields), fieldsForm({}), ct, (id) => id));
        setTakenOpen(true);
      } else if (refused.length > 0) {
        const routed = routeErrors(refused, (path) => {
          const f = fieldAt(path, ct.fields, fields, schema.blocks);
          return f && (f.label || f.key);
        }, new Set());
        setErrors(routed.fields);
        setFormError(routed.form.length ? `Couldn't ${action.toLowerCase()}: ${routed.form.join("\n")}` : "");
        if (Object.keys(routed.fields).length > 0) setFocusErrors((n) => n + 1);
      } else {
        setFormError(s === 403 ? `You don't have permission to change ${NOUN}: ${formMessage(err)}` : `Couldn't ${action.toLowerCase()}: ${formMessage(err)}`);
      }
    }
  }

  // With a working copy, Enter in a field never publishes: only the button
  // does. Without one, Enter saves, as Save would.
  return (
    <>
      <form ref={formRef} className="gp-editor" noValidate aria-label={ct.singular || ct.slug}
        onSubmit={(e) => { e.preventDefault(); if (!workingCopy) void create(); }}>
        {taken && !takenOpen && (
          <StaleBanner title={takenTitle} values={taken} busy={false} onLoadLatest={onReload} onShow={() => setTakenOpen(true)} />
        )}
        {(formError || sessionEnded) && (
          <p className="gp-error gp-editor__form-error" role="alert">{sessionEnded ? <SessionEnded /> : formError}</p>
        )}
        <div className="gp-editor__grid">
          <div className="gp-editor__main">
            {ct.fields.length > 0 ? <FieldList fields={ct.fields} values={fields} onChange={setField} errors={errors} />
              : <p className="gp-help">This settings type has no fields.</p>}
          </div>
          <div className="gp-editor__side">
            <section className="gp-panel" aria-labelledby="gp-panel-publish">
              <h2 id="gp-panel-publish" className="gp-panel__title">{action}</h2>
              <p className="gp-help" id="gp-settings-note">{workingCopy ? NOTE : NOTE_LIVE}</p>
              <div className="gp-actions">
                <button type={workingCopy ? "button" : "submit"} className="gp-button gp-button--primary" aria-busy={busy}
                  aria-disabled={taken ? true : undefined} aria-describedby="gp-settings-note"
                  onClick={workingCopy ? () => void create() : undefined}>{action}</button>
              </div>
            </section>
          </div>
        </div>
      </form>
      <StaleDialog open={takenOpen} title={takenTitle} values={taken ?? []}
        onClose={(v) => { setTakenOpen(false); if (v === "load") onReload(); }} />
    </>
  );
}

/** The entry exists: the fields on the draft lifecycle, or a live Save without the working copy. */
function SettingsForm({ ct, entry, draft, created }: { ct: ContentType; entry: Entry; draft: Draft | null; created: string }) {
  const { client, schema } = useAdmin();
  const { announce } = useKit();
  const workingCopy = schema.capabilities.working_copy;
  const singular = (ct.singular || ct.slug).toLowerCase();
  const staleTitle = `The ${singular} changed in another tab or by another editor.`;
  const [confirmDiscard, setConfirmDiscard] = useState(false);
  const d = useDraftLifecycle<null>({
    id: entry.id, type: ct,
    load: () => Promise.resolve({ entry, draft, extra: null }),
    // Without a working copy a save goes live: settings have no draft state.
    // With one, the screen edits only through the draft and publish routes.
    writeLive: (input) => client.singletons.save(ct.slug, { ...input, status: "published" }),
    noun: NOUN,
  });
  const { loaded, form, busy, phase, dirty, stale, state, setState, run } = d;
  useEffect(() => {
    if (created) setState(created);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  // The first save unmounted the create form and its focus with it: focus
  // goes to the first field once the form is here, or the state line.
  const ready = !!loaded && !!form;
  useEffect(() => {
    if (!created || !ready) return;
    const f = d.formRef.current;
    (f?.querySelector<HTMLElement>(".gp-editor__main :is(input, select, textarea, [contenteditable='true'])")
      ?? f?.querySelector<HTMLElement>("#gp-editor-state"))?.focus();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ready]);
  if (!loaded || !form) return <p>Loading…</p>;
  const current = loaded.entry;

  const onSave = () => run("save", async () => {
    if (await d.save()) {
      const msg = `Updated the site at ${formatTime(new Date())}.`;
      setState(msg);
      announce(msg);
    }
  });

  const published = current.status === "published";
  const pending = workingCopy && (current.has_draft || dirty);
  // Published with no draft and nothing typed: nothing to publish.
  const upToDate = published && workingCopy && !current.has_draft && !dirty;
  const stateText = workingCopy && phase === "saving" ? autosaveText("saving", "")
    : workingCopy && phase === "retrying" ? autosaveText("retrying", "")
    : stale ? `Not saved: the ${singular} changed elsewhere.`
    : phase === "failed" && state ? state
    : dirty ? UNSAVED
    : state || (!workingCopy ? "" : upToDate ? "Live and up to date" : "Changes save automatically as a draft.");
  return (
    <>
      <form ref={d.formRef} className="gp-editor" noValidate aria-label={ct.singular || ct.slug}
        onSubmit={(e) => { e.preventDefault(); void (workingCopy ? d.sched.current?.flush(true) : onSave()); }}>
        {stale && !d.staleOpen && (
          <StaleBanner title={staleTitle} values={d.staleValues} busy={busy === "reload"}
            onLoadLatest={() => void d.onLoadLatest()} onShow={() => d.setStaleOpen(true)} />
        )}
        {(d.formError || d.sessionEnded) && (
          <p className="gp-error gp-editor__form-error" role="alert">{d.sessionEnded ? <SessionEnded /> : d.formError}</p>
        )}
        <div className="gp-editor__grid" key={d.formRev}>
          <div className="gp-editor__main">
            {ct.fields.length > 0
              ? <FieldList fields={ct.fields} values={form.fields} onChange={d.setField} errors={d.errors.fields} />
              : <p className="gp-help">This settings type has no fields.</p>}
          </div>
          <div className="gp-editor__side">
            <section className="gp-panel" aria-labelledby="gp-panel-publish">
              <h2 id="gp-panel-publish" className="gp-panel__title">{workingCopy ? "Publish" : "Save"}</h2>
              <p className="gp-help" id="gp-settings-note">{workingCopy ? NOTE : NOTE_LIVE}</p>
              {pending && published && <p className="gp-help">Draft changes are saved but not live.</p>}
              <div className="gp-actions">
                {!workingCopy && (
                  <button type="submit" className="gp-button gp-button--primary" aria-busy={busy === "save"}>Save</button>
                )}
                {workingCopy && !upToDate && (
                  <button type="button" className="gp-button gp-button--primary" aria-busy={busy === "publish"}
                    aria-disabled={stale || undefined} aria-describedby={stale ? "gp-editor-state" : undefined} onClick={() => void d.onPublish()}>
                    {published ? "Publish changes" : "Publish"}
                  </button>
                )}
                {workingCopy && current.has_draft && (
                  <button type="button" className="gp-button" aria-busy={busy === "discard"} onClick={() => setConfirmDiscard(true)}>Discard changes</button>
                )}
              </div>
              <p className={stateText === UNSAVED ? "gp-editor__state gp-editor__state--quiet" : "gp-editor__state"} id="gp-editor-state" tabIndex={-1} data-testid="editor-state">{stateText}</p>
            </section>
          </div>
        </div>
      </form>
      <StaleDialog open={d.staleOpen} title={staleTitle} values={d.staleValues}
        onClose={(v) => { d.setStaleOpen(false); if (v === "load") void d.onLoadLatest(); }} />
      <Confirm
        open={confirmDiscard} title="Discard the draft changes?"
        message={`The draft is deleted, and the screen shows the live ${singular} again. The site doesn't change. This can't be undone.`}
        confirmLabel="Discard changes"
        onClose={(ok) => { setConfirmDiscard(false); if (ok) void d.onDiscard(); }}
      />
    </>
  );
}

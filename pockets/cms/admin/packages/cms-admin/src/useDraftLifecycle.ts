// The draft lifecycle an entry screen runs on: the first load, autosave of
// the working copy (AutosaveScheduler decides when), each save conditional on
// the draft token this tab holds, the stale state a save lost to another tab
// or editor leaves, and Publish, Discard and Load the latest on the same chain
// as the saves. Without the working copy, save() writes the entry and Publish
// saves first. A refused write's field errors land on their editors; an
// explicit action (Publish, Save) also moves focus to the first, autosave
// never does. The screens own their layout and the actions only they offer.

import { useCallback, useEffect, useRef, useState, type RefObject } from "react";
import type { ContentType, Draft, Entry, EntryInput } from "@gopernicus/cms-client";
import { fieldAt, formMessage, useKit } from "@gopernicus/cms-admin-kit";
import { AutosaveScheduler, autosaveText, retryable, type AutosaveKind, type Phase, type SaveOutcome } from "./autosave.ts";
import { statusOf } from "./boot.ts";
import { useAdmin } from "./context.tsx";
import {
  adoptSaved, clearFieldErrors, formFromEntry, inputFromForm, renderedSpine, routeErrors, sameForm, unsavedValues,
  type EntryForm, type RoutedErrors, type SpineField, type UnsavedValue,
} from "./entryForm.ts";
import { useLeaveGuard, type Settled } from "./router.tsx";
import { formatTime } from "./screens/format.ts";

export const noErrors: RoutedErrors = { spine: {}, fields: {}, form: [] };

export type Busy = "" | "save" | "publish" | "unpublish" | "delete" | "discard" | "reload" | "preview";

export interface Loaded<X> {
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
  /** What the screen loaded beside the entry (the editor's tags). */
  extra: X;
}

/** The first load: the entry, its pending draft (null for none) and the screen's extra. */
export interface Initial<X> {
  entry: Entry;
  draft: Draft | null;
  extra: X;
}

export interface DraftLifecycleOptions<X> {
  id: string;
  type: ContentType;
  /** The first load. Called once per screen, shared by StrictMode's second effect run. */
  load(): Promise<Initial<X>>;
  /** Writes the form without a working copy; default PUT entries/{id} keeping the entry's status. */
  writeLive?(input: EntryInput, entry: Entry): Promise<Entry>;
  /** What a refusal calls the thing being edited ("change {noun}"); default "this {singular}". */
  noun?: string;
  /** Names a term ID in the stale dialog; default the ID. */
  termName?(extra: X, id: string): string;
  /** Told each time the saved state changes (a save, publish, discard or reload). */
  onSaved?(): void;
}

export interface DraftLifecycle<X> {
  loaded: Loaded<X> | null;
  /** Set once the first load fails; the screen says why. */
  loadError: { err: unknown } | null;
  form: EntryForm | null;
  busy: Busy;
  errors: RoutedErrors;
  formError: string;
  setFormError(message: string): void;
  sessionEnded: boolean;
  /** The state line an action left ("Published at …"). */
  state: string;
  setState(text: string): void;
  phase: Phase;
  dirty: boolean;
  stale: boolean;
  staleValues: UnsavedValue[];
  staleOpen: boolean;
  setStaleOpen(open: boolean): void;
  /** Bumped when a reload replaces the form, so editors that hold their own state (rich text) start over. */
  formRev: number;
  formRef: RefObject<HTMLFormElement | null>;
  /** What the scheduler and the save chain read: always the latest render's values. */
  latest: RefObject<{ form: EntryForm | null; loaded: Loaded<X> | null }>;
  /** Autosave and the actions on its chain; null without the working copy or once unmounted. */
  sched: RefObject<AutosaveScheduler | null>;
  /** False once the screen is gone. */
  mounted: RefObject<boolean>;
  /** The last autosave state announced; only a change is announced. */
  announced: RefObject<AutosaveKind | "">;
  commit(l: Loaded<X>): void;
  set<K extends keyof EntryForm>(key: K, value: EntryForm[K]): void;
  setField(key: string, value: EntryForm["fields"][string] | undefined): void;
  /** Moves focus to the first field in error. */
  focusErrors(): void;
  refused(err: unknown, action: string, lead?: string, focus?: boolean): void;
  save(action?: string): Promise<boolean>;
  run(kind: Busy, work: () => Promise<void>): Promise<void>;
  onChain(work: (saveFirst: () => Promise<void>) => Promise<void>): Promise<void>;
  onPublish(): Promise<void> | undefined;
  onDiscard(): Promise<void>;
  onLoadLatest(): Promise<void>;
}

/** Reports whether form holds values the server does not have. */
function unsaved<X>(form: EntryForm, l: Loaded<X>): boolean {
  return !sameForm(form, l.saved) && !(l.echo !== null && sameForm(form, l.echo));
}

/**
 * Moves focus to the first field in error under form: the first invalid
 * control, or the first field message whose editor marks no control (a group
 * field from a plugin, say), opening any collapsed <details> around it.
 */
export function focusFirstError(form: HTMLElement | null): void {
  const hit = form?.querySelector<HTMLElement>('[aria-invalid="true"], .gp-field__error');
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
}

/** A refused write's API error code, read structurally like statusOf. */
export function codeOf(err: unknown): string | undefined {
  if (err instanceof Error && err.name === "CmsApiError") {
    const c = (err as Error & { code?: unknown }).code;
    if (typeof c === "string") return c;
  }
  return undefined;
}

export function useDraftLifecycle<X>(opts: DraftLifecycleOptions<X>): DraftLifecycle<X> {
  const { id, type: ct } = opts;
  const { client, schema, setNotice } = useAdmin();
  const { announce } = useKit();
  const singular = (ct.singular || ct.slug).toLowerCase();
  const workingCopy = schema.capabilities.working_copy;

  const [loaded, setLoaded] = useState<Loaded<X> | null>(null);
  const [loadError, setLoadError] = useState<{ err: unknown } | null>(null);
  const [form, setForm] = useState<EntryForm | null>(null);
  const [busy, setBusy] = useState<Busy>("");
  const [errors, setErrors] = useState<RoutedErrors>(noErrors);
  const [formError, setFormError] = useState("");
  const [sessionEnded, setSessionEnded] = useState(false);
  const [state, setState] = useState("");
  const [focusRequests, setFocusRequests] = useState(0);
  const [phase, setPhase] = useState<Phase>("idle");
  const [staleValues, setStaleValues] = useState<UnsavedValue[]>([]);
  const [staleOpen, setStaleOpen] = useState(false);
  const [formRev, setFormRev] = useState(0);
  const formRef = useRef<HTMLFormElement>(null);

  // What the scheduler and the save chain read: always the latest render's
  // values, never a stale closure's.
  const latest = useRef<{ form: EntryForm | null; loaded: Loaded<X> | null }>({ form: null, loaded: null });
  latest.current.form = form;
  /** The draft token this tab holds: the draft's updated_at, "" for none. */
  const token = useRef("");
  const sched = useRef<AutosaveScheduler | null>(null);
  const mounted = useRef(false);
  const announced = useRef<AutosaveKind | "">("");
  /** The first load, shared by StrictMode's second effect run so the entry and draft are fetched once. */
  const initial = useRef<Promise<Initial<X>> | null>(null);
  // The save the scheduler calls: the latest render's writeDraft.
  const write = useRef(writeDraft);
  write.current = writeDraft;
  const options = useRef(opts);
  options.current = opts;
  const changed = () => options.current.onSaved?.();

  const commit = (l: Loaded<X>) => {
    latest.current.loaded = l;
    setLoaded(l);
  };

  useEffect(() => {
    let live = true;
    initial.current ??= options.current.load();
    initial.current.then((i) => {
      if (!live) return;
      // The token comes from GET draft (null, a 404, means none), never from
      // the entry's updated_at.
      token.current = i.draft?.updated_at ?? "";
      const f = formFromEntry(i.entry, i.draft);
      commit({ entry: i.entry, saved: f, echo: null, extra: i.extra });
      setForm(f);
    }, (err: unknown) => {
      if (!live) return;
      setLoadError({ err });
    });
    return () => { live = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [client, id, workingCopy]);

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
    if (focusRequests === 0) return;
    focusFirstError(formRef.current);
  }, [focusRequests]);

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
      changed();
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
    const name = options.current.termName;
    setStaleValues(f && l ? unsavedValues(f, l.saved, ct, (tid) => (name ? name(l.extra, tid) : tid)) : []);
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
      if (placed && focus) setFocusRequests((n) => n + 1);
      else if (msg && !routed.form.length) announce(msg);
      return;
    }
    setErrors(noErrors);
    setState(lead === `Couldn't ${action}` ? "" : `${lead}.`);
    if (s === 401) setFormError("");
    else if (s === 403) setFormError(`You don't have permission to ${action} ${options.current.noun ?? `this ${singular}`}: ${formMessage(err)}`);
    else if (s === 409 && !ct.singleton) setFormError(`${lead}: ${formMessage(err)}. Another entry may already use this slug.`);
    else setFormError(`${lead}: ${formMessage(err)}`);
  }

  /** Writes the form to the entry (working copy off); true when it was saved. */
  async function save(action = "save"): Promise<boolean> {
    const sent = form!;
    try {
      const input = inputFromForm(sent, ct);
      const e = await (options.current.writeLive
        ? options.current.writeLive(input, loaded!.entry)
        : client.entries.update(id, { ...input, status: loaded!.entry.status }));
      const cur = latest.current.loaded!;
      commit({ ...cur, entry: e, saved: formFromEntry(e, null), echo: sent });
      setErrors(noErrors);
      setFormError("");
      setSessionEnded(false);
      changed();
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

  const onPublish = () => {
    if (stale) {
      announce("Load the latest first.");
      return;
    }
    const entry = loaded!.entry;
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
          changed();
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
    changed();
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
    changed();
    const msg = "Loaded the latest version.";
    setState(msg);
    announce(msg);
  }));

  return {
    loaded, loadError, form, busy, errors, formError, setFormError, sessionEnded, state, setState, phase, dirty, stale,
    staleValues, staleOpen, setStaleOpen, formRev, formRef, latest, sched, mounted, announced, commit, set, setField,
    focusErrors: () => setFocusRequests((n) => n + 1), refused, save, run, onChain, onPublish, onDiscard, onLoadLatest,
  };
}

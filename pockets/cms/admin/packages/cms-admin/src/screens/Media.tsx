// The media library: every file, newest first, with a filename search (kept
// in the URL) and "Load more"; an upload queue that sends the chosen files
// one at a time; and a detail dialog to edit alt text, copy the file's
// address and delete it.

import { useEffect, useId, useReducer, useRef, useState, type ReactNode } from "react";
import { formatBytes, uploadRefusal, type Asset } from "@gopernicus/cms-client";
import { AssetTile, CloseButton, Confirm, formMessage, Modal, useKit } from "@gopernicus/cms-admin-kit";
import { statusOf } from "../boot.ts";
import { ScreenTitle, SessionEnded, useAdmin } from "../context.tsx";
import { appendUnseen } from "../paging.ts";
import { useLeaveGuard, useRouter } from "../router.tsx";
import { mediaQuery, mediaSearch } from "../routes.ts";
import { emptyQueue, nextUpload, uploadReducer, uploadsPending, type UploadRow } from "../uploads.ts";
import { formatDateTime } from "./format.ts";

const PAGE_SIZE = 24;
const SEARCH_DELAY_MS = 300;
const COPIED_MS = 2000;
const LEAVE_MESSAGE = "Files are still waiting to upload. Leave and drop them?";

interface ListState {
  items: Asset[];
  cursor: string | undefined;
  loading: boolean;
  error: ReactNode;
}

const isImage = (a: { content_type: string }) => a.content_type.startsWith("image/");

/** Whether filename matches a search as the server's does: a case-insensitive literal substring (ASCII fold). */
function matches(filename: string, q: string): boolean {
  const fold = (s: string) => s.replace(/[A-Z]/g, (c) => c.toLowerCase());
  return !q || fold(filename).includes(fold(q));
}

/** Statuses the file itself causes (refused type, too large): retrying sends the same refusal. */
const FILE_REFUSALS = new Set([400, 413, 415]);

/** What a refused write says, other than a 401. */
function refusalText(err: unknown, action: string): string {
  if (statusOf(err) === 403) return `You can't ${action}: ${formMessage(err)}`;
  return `Couldn't ${action}: ${formMessage(err)}`;
}

/** What a refused write shows, in place. */
function refusal(err: unknown, action: string): ReactNode {
  return statusOf(err) === 401 ? <SessionEnded /> : refusalText(err, action);
}

export function Media() {
  const { client, schema } = useAdmin();
  const { announce } = useKit();
  const { search, setSearch } = useRouter();
  const query = mediaQuery(search);
  // The search the router holds now, for answers that land after it changed.
  const queryNow = useRef(query);
  queryNow.current = query;
  const [q, setQ] = useState(query);
  const [list, setList] = useState<ListState>({ items: [], cursor: undefined, loading: true, error: "" });
  const [denied, setDenied] = useState("");
  const [queue, dispatch] = useReducer(uploadReducer, emptyQueue);
  const [detail, setDetail] = useState<Asset | null>(null);
  const generation = useRef(0);
  const filtered = useRef(false);
  const heading = useRef<HTMLDivElement>(null);
  const focusHeading = useRef(false);
  const fileInput = useRef<HTMLInputElement>(null);
  const ids = { q: useId(), files: useId(), filesHelp: useId(), upload: useId() };
  const policy = schema.capabilities.upload;

  useLeaveGuard(uploadsPending(queue), LEAVE_MESSAGE);

  // Search waits for a pause in typing.
  useEffect(() => {
    const t = setTimeout(() => setSearch(mediaSearch(q)), SEARCH_DELAY_MS);
    return () => clearTimeout(t);
  }, [q, setSearch]);

  // The URL changed under the box (Back): follow it.
  useEffect(() => {
    setQ((cur) => (cur.trim() === query ? cur : query));
  }, [query]);

  useEffect(() => {
    let live = true;
    generation.current++;
    setList((l) => ({ ...l, loading: true, error: "" }));
    client.media.list({ q: query, limit: PAGE_SIZE }).then(
      (page) => {
        if (!live) return;
        setList({ items: page.items, cursor: page.has_more ? page.next_cursor : undefined, loading: false, error: "" });
        if (filtered.current) announce(`${page.items.length}${page.has_more ? "+" : ""} ${page.items.length === 1 ? "file" : "files"} shown.`);
      },
      (err: unknown) => {
        if (!live) return;
        if (statusOf(err) === 403) setDenied(formMessage(err));
        setList((l) => ({ ...l, loading: false, error: statusOf(err) === 401 ? <SessionEnded /> : formMessage(err) }));
      },
    );
    return () => { live = false; };
  }, [client, query, announce]);

  async function loadMore() {
    if (!list.cursor || list.loading) return;
    const gen = generation.current;
    setList((l) => ({ ...l, loading: true, error: "" }));
    try {
      const page = await client.media.list({ q: query, limit: PAGE_SIZE, cursor: list.cursor });
      if (gen !== generation.current) return;
      const items = appendUnseen(list.items, page.items);
      setList({ items, cursor: page.has_more ? page.next_cursor : undefined, loading: false, error: "" });
      announce(`${items.length - list.items.length} more loaded.`);
    } catch (err) {
      if (gen === generation.current) setList((l) => ({ ...l, loading: false, error: statusOf(err) === 401 ? <SessionEnded /> : formMessage(err) }));
    }
  }

  // The queue runs one upload at a time, in the order the files were chosen.
  const next = nextUpload(queue);
  useEffect(() => {
    if (!next) return;
    const row = next;
    dispatch({ type: "start", key: row.key });
    client.media.upload(row.file).then(
      (a) => {
        dispatch({ type: "done", key: row.key, asset: a });
        // A new file is the newest: it leads the grid when the search admits it.
        if (matches(a.filename, queryNow.current)) {
          setList((l) => ({ ...l, items: appendUnseen([a], l.items) }));
        }
        announce(`${a.filename} uploaded.`);
      },
      (err: unknown) => {
        const status = statusOf(err);
        const signedOut = status === 401;
        const message = signedOut ? "" : refusalText(err, "upload the file");
        // Retry is for a lapse (401, a server error, the network), not a refusal of the file.
        const retry = status === undefined || !FILE_REFUSALS.has(status);
        dispatch({ type: "fail", key: row.key, failure: { message, signedOut, retry } });
        announce(signedOut ? `Uploads stopped: your session ended.` : `${row.file.name}: ${message}`);
      },
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [next?.key]);

  // After a delete the tile and its dialog are gone: the heading takes focus.
  useEffect(() => {
    if (!focusHeading.current) return;
    focusHeading.current = false;
    heading.current?.querySelector<HTMLElement>("h1")?.focus();
  });

  function choose(files: FileList | null) {
    if (!files || files.length === 0) return;
    const chosen = Array.from(files);
    dispatch({ type: "add", files: chosen, refusal: (f) => uploadRefusal(f, schema.capabilities) });
    announce(`${chosen.length} ${chosen.length === 1 ? "file" : "files"} queued.`);
  }

  function assetChanged(a: Asset) {
    setList((l) => ({ ...l, items: l.items.map((x) => (x.id === a.id ? a : x)) }));
    dispatch({ type: "asset", id: a.id, asset: a });
    setDetail((d) => (d?.id === a.id ? a : d));
  }

  function assetDeleted(a: Asset) {
    setDetail(null);
    setList((l) => ({ ...l, items: l.items.filter((x) => x.id !== a.id) }));
    dispatch({ type: "asset", id: a.id, asset: null });
    announce(`${a.filename} deleted.`);
    focusHeading.current = true;
  }

  if (denied) {
    return (
      <>
        <ScreenTitle>You don't have access</ScreenTitle>
        <p className="gp-error" role="alert">{denied}</p>
      </>
    );
  }

  return (
    <>
      <div ref={heading}><ScreenTitle>Media</ScreenTitle></div>

      <section className="gp-media__upload" aria-labelledby={ids.upload}>
        <h2 id={ids.upload} className="gp-admin__subtitle">Upload</h2>
        <div className="gp-field">
          <label htmlFor={ids.files}>Choose files</label>
          {policy && (
            <p id={ids.filesHelp} className="gp-help">
              Up to {formatBytes(policy.max_bytes)} each{policy.allowed_types.length > 0 ? `: ${policy.allowed_types.join(", ")}` : ""}.
              Files upload one at a time.
            </p>
          )}
          <input ref={fileInput} id={ids.files} type="file" multiple
            accept={policy?.allowed_types.join(",") || undefined}
            aria-describedby={policy ? ids.filesHelp : undefined}
            onChange={(e) => { choose(e.target.files); e.target.value = ""; }} />
        </div>
        {queue.stopped && (
          <p className="gp-error" role="alert"><SessionEnded /> Retry a file to start again.</p>
        )}
        {queue.rows.length > 0 && (
          <ul className="gp-uploads" aria-label="Uploads">
            {queue.rows.map((r) => (
              <UploadItem key={r.key} row={r}
                onCancel={() => { dispatch({ type: "cancel", key: r.key }); announce(`${r.file.name} removed from the queue.`); fileInput.current?.focus(); }}
                onRetry={() => dispatch({ type: "retry", key: r.key })}
                onAltSaved={assetChanged} />
            ))}
          </ul>
        )}
      </section>

      <search className="gp-admin__filters">
        <form onSubmit={(e) => { e.preventDefault(); filtered.current = true; setSearch(mediaSearch(q)); }}>
          <div className="gp-field">
            <label htmlFor={ids.q}>Search filenames</label>
            <input id={ids.q} type="search" name="q" className="gp-input" value={q} autoComplete="off" spellCheck={false}
              onChange={(e) => { filtered.current = true; setQ(e.target.value); }} />
          </div>
        </form>
      </search>

      {list.error && <p className="gp-error" role="alert">{list.error}</p>}
      {list.items.length > 0 && (
        <ul className="gp-grid gp-media__grid" aria-label="Files">
          {list.items.map((a) => (
            <li key={a.id}>
              <button type="button" className="gp-asset" onClick={() => setDetail(a)}>
                <AssetTile asset={a} label={a.filename} />
              </button>
            </li>
          ))}
        </ul>
      )}
      {!list.loading && !list.error && list.items.length === 0 && (
        <p>{query ? "No files match." : "No files yet."}</p>
      )}
      {list.loading && list.items.length === 0 && <p>Loading…</p>}
      {list.cursor && (
        // Never disabled while loading: a disabled button drops keyboard focus.
        <button type="button" className="gp-button gp-media__more" aria-busy={list.loading} onClick={() => void loadMore()}>
          {list.loading ? "Loading…" : "Load more"}
        </button>
      )}

      <MediaDetail asset={detail} onClose={() => setDetail(null)} onSaved={assetChanged} onDeleted={assetDeleted} />
    </>
  );
}

/** One file in the upload queue. */
function UploadItem({ row, onCancel, onRetry, onAltSaved }: {
  row: UploadRow; onCancel(): void; onRetry(): void; onAltSaved(a: Asset): void;
}) {
  const name = row.file.name;
  const progressId = useId();
  return (
    <li className={`gp-uploads__row gp-uploads__row--${row.state}`}>
      <span className="gp-uploads__name">{name}</span>
      {row.state === "waiting" && (
        <>
          <span className="gp-uploads__state">Waiting</span>
          <button type="button" className="gp-button" onClick={onCancel}>
            Cancel<span className="gp-visually-hidden"> {name}</span>
          </button>
        </>
      )}
      {row.state === "uploading" && (
        <>
          <span id={progressId} className="gp-uploads__state">Uploading…</span>
          {/* Indeterminate: fetch reports no byte progress. */}
          <progress className="gp-uploads__progress" aria-labelledby={progressId} />
        </>
      )}
      {row.state === "done" && <span className="gp-uploads__state">Uploaded</span>}
      {row.state === "failed" && (
        <>
          <span className="gp-uploads__state">Failed</span>
          {row.failure?.retry && (
            <button type="button" className="gp-button" onClick={onRetry}>
              Retry<span className="gp-visually-hidden"> {name}</span>
            </button>
          )}
          <p className="gp-error gp-uploads__error">{row.failure?.signedOut ? "Stopped: your session ended." : row.failure?.message}</p>
        </>
      )}
      {row.state === "done" && row.asset && isImage(row.asset) && <InlineAlt asset={row.asset} onSaved={onAltSaved} />}
    </li>
  );
}

/** A done image's alt text, edited in its queue row. */
function InlineAlt({ asset, onSaved }: { asset: Asset; onSaved(a: Asset): void }) {
  const { client } = useAdmin();
  const [alt, setAlt] = useState(asset.alt);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<ReactNode>("");
  const id = useId();

  async function save() {
    if (busy) return;
    setBusy(true);
    setNote("");
    try {
      const a = await client.media.updateAlt(asset.id, alt.trim());
      onSaved(a);
      setAlt(a.alt);
      setNote("Saved.");
    } catch (err) {
      setNote(refusal(err, "save the alt text"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className="gp-uploads__alt" noValidate
      onSubmit={(e) => { e.preventDefault(); void save(); }}>
      <label htmlFor={`${id}-alt`}>Alt text<span className="gp-visually-hidden"> for {asset.filename}</span></label>
      <input id={`${id}-alt`} type="text" className="gp-input" autoComplete="off" value={alt}
        aria-describedby={note ? `${id}-note` : undefined}
        onChange={(e) => { setAlt(e.target.value); setNote(""); }} />
      <button type="submit" className="gp-button" aria-busy={busy}>
        Save alt text<span className="gp-visually-hidden"> for {asset.filename}</span>
      </button>
      <p id={`${id}-note`} role="status" className={note === "Saved." || !note ? "gp-help" : "gp-error"}>{note}</p>
    </form>
  );
}

/** One file's details in a dialog: alt text, its address, delete. */
function MediaDetail({ asset, onClose, onSaved, onDeleted }: {
  asset: Asset | null; onClose(): void; onSaved(a: Asset): void; onDeleted(a: Asset): void;
}) {
  const { client } = useAdmin();
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState<ReactNode>("");
  const a = asset;

  useEffect(() => { setError(""); }, [asset?.id]);

  async function remove(target: Asset) {
    setError("");
    try {
      await client.media.remove(target.id);
      onDeleted(target);
    } catch (err) {
      setError(refusal(err, "delete the file"));
    }
  }

  return (
    <>
      <Modal open={asset !== null} title={a?.filename ?? ""} className="gp-dialog--wide gp-media__detail" onClose={onClose}>
        {a && (
          <>
            <div className="gp-media__preview">
              {isImage(a)
                ? <img src={a.url} alt={a.alt} width={a.width || undefined} height={a.height || undefined} />
                : <AssetTile asset={a} label={a.content_type} />}
            </div>
            <dl className="gp-media__facts">
              <dt>Type</dt><dd>{a.content_type}</dd>
              <dt>Size</dt><dd>{formatBytes(a.size)}</dd>
              {a.width > 0 && <><dt>Dimensions</dt><dd>{a.width} × {a.height} pixels</dd></>}
              <dt>Uploaded</dt><dd><time dateTime={a.created_at}>{formatDateTime(a.created_at)}</time></dd>
            </dl>
            {isImage(a) && <DetailAlt key={a.id} asset={a} onSaved={onSaved} />}
            <CopyUrl key={`url-${a.id}`} url={new URL(a.url, window.location.origin).href} />
            {error && <p className="gp-error" role="alert">{error}</p>}
            <div className="gp-dialog__actions">
              <button type="button" className="gp-button gp-button--danger" onClick={() => setConfirming(true)}>Delete file</button>
              <CloseButton value="">Close</CloseButton>
            </div>
          </>
        )}
      </Modal>
      <Confirm
        open={confirming && asset !== null}
        title={`Delete “${a?.filename ?? ""}”?`}
        message="Entries using this file will show nothing in its place. This can't be undone."
        confirmLabel="Delete file"
        onClose={(ok) => {
          setConfirming(false);
          if (ok && asset) void remove(asset);
        }}
      />
    </>
  );
}

/** The alt text field in the detail dialog. */
function DetailAlt({ asset, onSaved }: { asset: Asset; onSaved(a: Asset): void }) {
  const { client } = useAdmin();
  const [alt, setAlt] = useState(asset.alt);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<ReactNode>("");
  const id = useId();

  async function save() {
    if (busy) return;
    setBusy(true);
    setNote("");
    try {
      const a = await client.media.updateAlt(asset.id, alt.trim());
      onSaved(a);
      setAlt(a.alt);
      setNote("Saved.");
    } catch (err) {
      setNote(refusal(err, "save the alt text"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="gp-field">
      <label htmlFor={`${id}-alt`}>Alt text</label>
      <p id={`${id}-help`} className="gp-help">Describe the image for people who cannot see it. Leave it empty for a decorative image.</p>
      <div className="gp-media__row">
        <input id={`${id}-alt`} type="text" className="gp-input" autoComplete="off" value={alt} data-autofocus=""
          aria-describedby={[`${id}-help`, note ? `${id}-note` : ""].filter(Boolean).join(" ")}
          onChange={(e) => { setAlt(e.target.value); setNote(""); }} />
        <button type="button" className="gp-button" aria-busy={busy} onClick={() => void save()}>Save alt text</button>
      </div>
      <p id={`${id}-note`} role="status" className={note === "Saved." || !note ? "gp-help" : "gp-error"}>{note}</p>
    </div>
  );
}

/**
 * Copies the file's address (Modern Web Guidance "copy-button"): the
 * Clipboard API, with the outcome in a status bubble beside the button; when
 * the browser refuses, a read-only field holding the address, selected, so
 * the editor can copy it by hand.
 */
function CopyUrl({ url }: { url: string }) {
  const [tip, setTip] = useState("");
  const [fallback, setFallback] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const field = useRef<HTMLInputElement>(null);
  const id = useId();

  useEffect(() => () => clearTimeout(timer.current), []);
  useEffect(() => {
    if (fallback) field.current?.select();
  }, [fallback]);

  // The message lands a frame after the region empties, so a repeat of the
  // same message is announced again (Modern Web Guidance "copy-button").
  function report(message: string) {
    clearTimeout(timer.current);
    setTip("");
    requestAnimationFrame(() => setTip(message));
    timer.current = setTimeout(() => setTip(""), COPIED_MS);
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(url);
      report("Copied");
    } catch {
      report("Copy failed");
      setFallback(true);
    }
  }

  return (
    <div className="gp-field">
      <span className="gp-media__copy">
        <button type="button" className="gp-button" onClick={() => void copy()}>Copy URL</button>
        <span className="gp-media__tip" role="status">{tip}</span>
      </span>
      {fallback && (
        <>
          <label htmlFor={`${id}-url`}>File address</label>
          <p id={`${id}-help`} className="gp-help">Your browser didn't allow copying. Select the address and copy it.</p>
          <input ref={field} id={`${id}-url`} type="text" className="gp-input" readOnly value={url}
            aria-describedby={`${id}-help`} onFocus={(e) => e.target.select()} />
        </>
      )}
    </div>
  );
}

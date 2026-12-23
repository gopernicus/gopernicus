// The media and entry pickers, and the image and relation editors built on them.

import { useEffect, useId, useRef, useState } from "react";
import { uploadRefusal, type Asset, type EntrySummary } from "@gopernicus/cms-client";
import { AssetTile } from "../AssetTile.tsx";
import { useKit, type EditorProps } from "../context.tsx";
import { formMessage } from "../errors.ts";
import { CloseButton, Modal, useModalClose } from "../Modal.tsx";

export interface MediaPickerProps {
  open: boolean;
  /** warning is set when the chosen upload went through but something after it failed. */
  onClose(asset: Asset | null, warning?: string): void;
}

const MEDIA_PAGE_SIZE = 24;
const MEDIA_SEARCH_DELAY_MS = 300;

/** The images of a page; the media list holds every file type. */
const images = (as: readonly Asset[]) => as.filter((a) => a.content_type.startsWith("image/"));

/**
 * Pages through the image assets, newest first, with a filename search and
 * "Load more", and offers an upload. A page holds every file type, so one
 * with few images shows few; Load more reads the next.
 */
export function MediaPicker({ open, onClose }: MediaPickerProps) {
  const { client, schema, announce } = useKit();
  const [assets, setAssets] = useState<Asset[] | null>(null);
  const [cursor, setCursor] = useState<string | undefined>(undefined);
  const [loading, setLoading] = useState(false);
  const [q, setQ] = useState("");
  const [query, setQuery] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [alt, setAlt] = useState("");
  const uploadId = useId();
  const altId = useId();
  const searchId = useId();
  // The upload finishes outside the dialog's render, so it closes the dialog
  // through a ref its body fills in.
  const closeWith = useRef<((v: string) => void) | null>(null);
  // Bumped by every fresh load, so a "Load more" answer for an older search is dropped.
  const generation = useRef(0);

  useEffect(() => {
    if (!open) return;
    setError("");
    setAlt("");
    setQ("");
    setQuery("");
  }, [open]);

  useEffect(() => {
    const t = setTimeout(() => setQuery(q.trim()), MEDIA_SEARCH_DELAY_MS);
    return () => clearTimeout(t);
  }, [q]);

  useEffect(() => {
    if (!open) return;
    let live = true;
    const gen = ++generation.current;
    setLoading(true);
    client.media.list({ q: query, limit: MEDIA_PAGE_SIZE }).then(
      (p) => {
        if (!live || gen !== generation.current) return;
        setAssets(images(p.items));
        setCursor(p.has_more ? p.next_cursor : undefined);
        setLoading(false);
        setError("");
      },
      (e: unknown) => { if (live) { setLoading(false); setError(formMessage(e)); } },
    );
    return () => { live = false; };
  }, [open, query, client]);

  async function loadMore() {
    if (!cursor || loading) return;
    const gen = generation.current;
    setLoading(true);
    try {
      const p = await client.media.list({ q: query, limit: MEDIA_PAGE_SIZE, cursor });
      if (gen !== generation.current) return;
      const seen = new Set((assets ?? []).map((a) => a.id));
      const more = images(p.items).filter((a) => !seen.has(a.id));
      setAssets([...(assets ?? []), ...more]);
      setCursor(p.has_more ? p.next_cursor : undefined);
      announce(`${more.length} more ${more.length === 1 ? "image" : "images"} loaded.`);
    } catch (e) {
      if (gen === generation.current) setError(formMessage(e));
    } finally {
      if (gen === generation.current) setLoading(false);
    }
  }

  async function upload(file: File) {
    const refused = uploadRefusal(file, schema.capabilities);
    if (refused) {
      setError(refused);
      return;
    }
    setBusy(true);
    setError("");
    try {
      // The upload is kept and chosen even when its alt text then fails to save.
      uploaded.current = await client.media.upload(file);
      if (alt.trim() && client.media.updateAlt) {
        try {
          uploaded.current = await client.media.updateAlt(uploaded.current.id, alt.trim());
        } catch {
          warning.current = "Image uploaded; alt text not saved.";
        }
      }
      closeWith.current?.(uploaded.current.id);
    } catch (e) {
      setError(formMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const uploaded = useRef<Asset | null>(null);
  const warning = useRef<string | undefined>(undefined);
  return (
    <Modal open={open} title="Choose an image" className="gp-dialog--wide" onClose={(v) => {
      const fromUpload = uploaded.current?.id === v;
      const a = fromUpload ? uploaded.current : assets?.find((x) => x.id === v);
      const w = fromUpload ? warning.current : undefined;
      uploaded.current = null;
      warning.current = undefined;
      onClose(a ?? null, w);
    }}>
      {client.media.updateAlt && <div className="gp-field">
        <label htmlFor={altId}>Alt text for the upload</label>
        <p id={`${altId}-help`} className="gp-help">Describe the image for people who cannot see it. Leave it empty for a decorative image.</p>
        <input id={altId} type="text" className="gp-input" aria-describedby={`${altId}-help`} disabled={busy}
          value={alt} onChange={(e) => setAlt(e.target.value)} />
      </div>}
      <div className="gp-field">
        <label htmlFor={uploadId}>Upload an image</label>
        <input id={uploadId} type="file" accept="image/*" disabled={busy}
          onChange={(e) => { const f = e.target.files?.[0]; e.target.value = ""; if (f) void upload(f); }} />
      </div>
      <div className="gp-field">
        <label htmlFor={searchId}>Search filenames</label>
        <input id={searchId} type="search" className="gp-input" autoComplete="off" spellCheck={false}
          value={q} onChange={(e) => setQ(e.target.value)} />
      </div>
      {error && <p className="gp-error" role="alert">{error}</p>}
      {assets === null && !error && <p>Loading…</p>}
      {assets?.length === 0 && !loading && (
        <p>{cursor ? "No images here yet. Load more to look further." : query ? "No images match." : "No images yet."}</p>
      )}
      <CloseBridge target={closeWith} />
      <ul className="gp-grid" aria-label="Images">
        {assets?.map((a) => (
          <li key={a.id}>
            <CloseButton value={a.id} className="gp-asset">
              <AssetTile asset={a} />
            </CloseButton>
          </li>
        ))}
      </ul>
      {cursor && (
        // Never disabled while loading: a disabled button drops keyboard focus.
        <button type="button" className="gp-button gp-picker__more" aria-busy={loading} onClick={() => void loadMore()}>
          {loading ? "Loading…" : "Load more"}
        </button>
      )}
      <div className="gp-dialog__actions">
        <CloseButton value="">Cancel</CloseButton>
      </div>
    </Modal>
  );
}

export interface EntryPickerProps {
  open: boolean;
  /** The content type to search; empty offers a choice of types. */
  type: string;
  onClose(entry: EntrySummary | null): void;
}

/** Searches entries of a type by title. */
export function EntryPicker({ open, type, onClose }: EntryPickerProps) {
  const { client, schema } = useKit();
  const [chosenType, setChosenType] = useState(type || schema.types[0]?.slug || "");
  const [q, setQ] = useState("");
  const [items, setItems] = useState<EntrySummary[] | null>(null);
  const [error, setError] = useState("");
  const searchId = useId();
  const typeId = useId();

  useEffect(() => {
    if (!open || !chosenType) return;
    let live = true;
    const t = setTimeout(() => {
      client.entries.list({ type: chosenType, q, limit: 20 }).then(
        (p) => { if (live) { setItems(p.items); setError(""); } },
        (e: unknown) => live && setError(formMessage(e)),
      );
    }, 200);
    return () => { live = false; clearTimeout(t); };
  }, [open, chosenType, q, client]);

  return (
    <Modal open={open} title="Choose an entry" onClose={(v) => onClose(items?.find((x) => x.id === v) ?? null)}>
      {!type && (
        <div className="gp-field">
          <label htmlFor={typeId}>Type</label>
          <select id={typeId} className="gp-select" value={chosenType} onChange={(e) => setChosenType(e.target.value)}>
            {schema.types.map((t) => <option key={t.slug} value={t.slug}>{t.singular || t.slug}</option>)}
          </select>
        </div>
      )}
      <div className="gp-field">
        <label htmlFor={searchId}>Search by title</label>
        <input id={searchId} type="search" className="gp-input" data-autofocus="" value={q} onChange={(e) => setQ(e.target.value)} />
      </div>
      {error && <p className="gp-error" role="alert">{error}</p>}
      <ul className="gp-choices" aria-label="Entries">
        {items?.map((it) => (
          <li key={it.id}>
            <CloseButton value={it.id} className="gp-choice">
              {it.title || it.slug} <span className="gp-help">{it.status}</span>
            </CloseButton>
          </li>
        ))}
      </ul>
      {items?.length === 0 && <p>No matches.</p>}
      <div className="gp-dialog__actions">
        <CloseButton value="">Cancel</CloseButton>
      </div>
    </Modal>
  );
}

/** Loads an entry's title for display; "" while loading or when missing. */
export function useEntryTitle(id: string): string {
  const { client } = useKit();
  const [title, setTitle] = useState("");
  useEffect(() => {
    if (!id) { setTitle(""); return; }
    let live = true;
    client.entries.get(id).then((e) => live && setTitle(e.title || e.slug), () => live && setTitle(`missing entry ${id}`));
    return () => { live = false; };
  }, [id, client]);
  return title;
}

// The field's <label for> would name a picker button by the field alone, hiding
// its visible text ("Choose image"); naming it by itself then the label keeps
// the visible text in the accessible name (WCAG 2.5.3).
export function ImageEditor({ value, onChange, id, labelId, describedBy, invalid }: EditorProps) {
  const { client, announce } = useKit();
  const assetId = typeof value === "string" ? value : "";
  const [asset, setAsset] = useState<Asset | null>(null);
  const [open, setOpen] = useState(false);
  const [warning, setWarning] = useState("");

  useEffect(() => {
    if (!assetId) { setAsset(null); return; }
    let live = true;
    client.media.get(assetId).then((a) => live && setAsset(a), () => live && setAsset(null));
    return () => { live = false; };
  }, [assetId, client]);

  return (
    <div className="gp-picked">
      {asset ? (
        <figure className="gp-picked__preview">
          <img src={asset.url} alt={asset.alt} width={asset.width || undefined} height={asset.height || undefined} />
          <figcaption>{asset.alt || asset.filename}</figcaption>
        </figure>
      ) : assetId ? <p className="gp-help">Image {assetId}</p> : <p className="gp-help">No image chosen.</p>}
      <div className="gp-actions">
        <button id={id} type="button" className="gp-button" aria-labelledby={`${id} ${labelId}`} aria-describedby={describedBy} aria-invalid={invalid || undefined} onClick={() => setOpen(true)}>
          {assetId ? "Change image" : "Choose image"}
        </button>
        {assetId && <button type="button" className="gp-button" onClick={() => onChange(undefined)}>Remove image</button>}
      </div>
      {warning && <p className="gp-error">{warning}</p>}
      <MediaPicker open={open} onClose={(a, w) => { setOpen(false); setWarning(w ?? ""); if (w) announce(w); if (a) onChange(a.id); }} />
    </div>
  );
}

export function RelationEditor({ field, value, onChange, id, labelId, describedBy, invalid }: EditorProps) {
  const entryId = typeof value === "string" ? value : "";
  const title = useEntryTitle(entryId);
  const [open, setOpen] = useState(false);
  return (
    <div className="gp-picked">
      <p className="gp-help">{entryId ? title || "Loading…" : "No entry chosen."}</p>
      <div className="gp-actions">
        <button id={id} type="button" className="gp-button" aria-labelledby={`${id} ${labelId}`} aria-describedby={describedBy} aria-invalid={invalid || undefined} onClick={() => setOpen(true)}>
          {entryId ? "Change entry" : "Choose entry"}
        </button>
        {entryId && <button type="button" className="gp-button" onClick={() => onChange(undefined)}>Clear</button>}
      </div>
      <EntryPicker open={open} type={field.rel_to ?? ""} onClose={(e) => { setOpen(false); if (e) onChange(e.id); }} />
    </div>
  );
}

/** Exposes the enclosing Modal's close function through a ref, for async work. */
function CloseBridge({ target }: { target: { current: ((v: string) => void) | null } }) {
  target.current = useModalClose();
  return null;
}

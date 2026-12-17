import { useEffect, useState } from "react";
import type { EditorProps } from "../context.tsx";
import { safeHref } from "../richtext.ts";
import { asLink, linkToValue, type LinkValue } from "../values.ts";
import { EntryPicker, useEntryTitle } from "./pickers.tsx";

/** A link: an href, an internal entry (which wins when it resolves), a label, new tab. */
export function LinkEditor({ value, onChange, id, describedBy, invalid }: EditorProps) {
  // Local state, so a label typed before any target is kept (a link to
  // nowhere is unset on the wire).
  const [link, setLink] = useState<LinkValue>(() => asLink(value));
  useEffect(() => {
    if (JSON.stringify(linkToValue(link)) !== JSON.stringify(value ?? undefined)) setLink(asLink(value));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value]);
  const title = useEntryTitle(link.entryID ?? "");
  const [open, setOpen] = useState(false);
  const set = (patch: Partial<LinkValue>) => {
    const next = { ...link, ...patch };
    setLink(next);
    onChange(linkToValue(next));
  };
  const hrefBad = !!link.href && !safeHref(link.href);

  return (
    <div className="gp-link">
      <div className="gp-field">
        <label htmlFor={`${id}-href`}>URL</label>
        <input id={`${id}-href`} type="text" className="gp-input" inputMode="url" aria-describedby={[describedBy, hrefBad ? `${id}-href-error` : ""].filter(Boolean).join(" ") || undefined}
          aria-invalid={hrefBad || invalid === true} value={link.href ?? ""} onChange={(e) => set({ href: e.target.value })} />
        {hrefBad && <p id={`${id}-href-error`} className="gp-error">Use a path starting with /, a #fragment, or an http(s), mailto: or tel: URL.</p>}
      </div>
      <div className="gp-field">
        <span className="gp-label">Internal entry</span>
        <p className="gp-help">{link.entryID ? title || "Loading…" : "None"}</p>
        <div className="gp-actions">
          <button type="button" className="gp-button" onClick={() => setOpen(true)}>{link.entryID ? "Change entry" : "Choose entry"}</button>
          {link.entryID && <button type="button" className="gp-button" onClick={() => set({ entryID: "" })}>Clear entry</button>}
        </div>
      </div>
      <div className="gp-field">
        <label htmlFor={`${id}-text`}>Link text</label>
        <input id={`${id}-text`} type="text" className="gp-input" value={link.label ?? ""} onChange={(e) => set({ label: e.target.value })} />
      </div>
      <div className="gp-field gp-field--inline">
        <input id={`${id}-newtab`} type="checkbox" className="gp-checkbox" checked={link.newTab === true} onChange={(e) => set({ newTab: e.target.checked })} />
        <label htmlFor={`${id}-newtab`}>Open in a new tab</label>
      </div>
      <EntryPicker open={open} type="" onClose={(e) => { setOpen(false); if (e) set({ entryID: e.id }); }} />
    </div>
  );
}

// What an editor shows once a save lost to another tab or editor: a banner in
// the form while it stays stale, and the dialog with this tab's unsaved values
// to copy before loading the latest.

import { CloseButton, Modal } from "@gopernicus/cms-admin-kit";
import type { UnsavedValue } from "../entryForm.ts";

/** The banner in a stale form: Load the latest, and the dialog again when there is anything to copy. */
export function StaleBanner({ title, values, busy, onLoadLatest, onShow }: {
  title: string; values: readonly UnsavedValue[]; busy: boolean; onLoadLatest(): void; onShow(): void;
}) {
  return (
    <div className="gp-editor__stale" role="alert">
      <p>{title} This tab's changes aren't being saved.</p>
      <div className="gp-actions">
        <button type="button" className="gp-button gp-button--primary" aria-busy={busy} onClick={onLoadLatest}>Load the latest</button>
        {values.length > 0 && <button type="button" className="gp-button" onClick={onShow}>Show this tab's changes</button>}
      </div>
    </div>
  );
}

/** The stale dialog; it closes with "load" when the editor chose Load the latest. */
export function StaleDialog({ open, title, values, onClose }: {
  open: boolean; title: string; values: readonly UnsavedValue[]; onClose(value: string): void;
}) {
  return (
    <Modal open={open} title={title} className="gp-stale" onClose={onClose}>
      <p>
        This tab's changes weren't saved, so nothing was overwritten. Load the latest version to keep editing
        {values.length > 0 ? ", after copying anything below you want to keep." : "."}
      </p>
      {values.length > 0 ? (
        <div className="gp-stale__values">
          {values.map((v, i) => (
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
        <CloseButton value="load" className="gp-button gp-button--primary" autoFocusOnOpen={values.length === 0}>Load the latest</CloseButton>
      </div>
    </Modal>
  );
}

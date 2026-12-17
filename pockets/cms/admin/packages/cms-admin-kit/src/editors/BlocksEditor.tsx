import { useRef, useState } from "react";
import type { BlockDef, JsonValue } from "@gopernicus/cms-client";
import { useKit, type EditorProps } from "../context.tsx";
import { FieldList } from "../FieldEditor.tsx";
import { CloseButton, Confirm, Modal } from "../Modal.tsx";
import { errorsUnder } from "../fieldErrors.ts";
import { allowedBlocks, canNest, duplicateBlock, insertAt, moveItem, newId, removeAt, type Block } from "../tree.ts";
import { useMoveFocus } from "./useMoveFocus.ts";

/** A one-line preview for a collapsed block: its first non-empty text field. */
function preview(b: Block, def: BlockDef | undefined): string {
  for (const f of def?.fields ?? []) {
    const v = b.data?.[f.key];
    if (f.kind === "text" && typeof v === "string" && v.trim()) return v.trim();
  }
  return "";
}

/** The block tree: blocks as collapsible cards, added from the slot's allowed types, reordered with buttons. */
export function BlocksEditor({ field, value, onChange, id, depth, errors, invalid }: EditorProps) {
  const { schema, announce } = useKit();
  const items = Array.isArray(value) ? (value as unknown as Block[]) : [];
  const allowed = allowedBlocks(field, schema.blocks);
  const slot = field.label || field.key;
  const root = useRef<HTMLDivElement>(null);
  const focusMoved = useMoveFocus(root);
  // After a removal the invoking button is gone, so focus goes to the add button.
  const addButton = useRef<HTMLButtonElement>(null);
  const focusAdd = () => requestAnimationFrame(() => addButton.current?.focus());
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<number | null>(null);
  const defOf = (b: Block) => schema.blocks.find((d) => d.type === b.type);
  const labelOf = (b: Block) => defOf(b)?.label || b.type;

  const emit = (next: Block[]) => onChange(next.length ? (next as unknown as JsonValue) : undefined);
  const setData = (i: number, key: string, v: JsonValue | undefined) => {
    const b = items[i]!;
    const data = { ...(b.data ?? {}) };
    if (v === undefined) delete data[key];
    else data[key] = v;
    emit(items.map((x, j) => (j === i ? { ...x, data } : x)));
  };
  const move = (i: number, to: number) => {
    focusMoved(items[i]!.id, to < i ? "up" : "down");
    emit(moveItem(items, i, to));
    announce(`${labelOf(items[i]!)} moved to position ${to + 1} of ${items.length}.`);
  };
  const add = (def: BlockDef) => {
    emit(insertAt(items, items.length, { id: newId(), type: def.type, data: {} }));
    announce(`${def.label || def.type} block added at position ${items.length + 1}.`);
  };

  if (!canNest(depth)) {
    return <p className="gp-error">These blocks nest too deep to edit here.</p>;
  }
  return (
    <div ref={root} className="gp-blocks">
      <ol className="gp-items">
        {items.map((b, i) => {
          const def = defOf(b);
          const p = preview(b, def);
          return (
            <li key={b.id} className="gp-item">
              <details className="gp-block" open>
                <summary>
                  <span className="gp-block__label">{labelOf(b)}</span>
                  {p && <span className="gp-block__preview"> — {p}</span>}
                </summary>
                <div className="gp-block__body">
                  {def ? (
                    <FieldList fields={def.fields} values={b.data} onChange={(k, v) => setData(i, k, v)} depth={depth + 1} idPrefix={`${id}-${b.id}`} errors={errorsUnder(errors, b.id)} />
                  ) : (
                    <p className="gp-error">Block type “{b.type}” is not registered; its data is kept as is.</p>
                  )}
                  <div className="gp-actions" role="group" aria-label={`${labelOf(b)} block ${i + 1} actions`}>
                    <button type="button" className="gp-button" data-gp-move={`${b.id}:up`} disabled={i === 0} onClick={() => move(i, i - 1)}>Move up</button>
                    <button type="button" className="gp-button" data-gp-move={`${b.id}:down`} disabled={i === items.length - 1} onClick={() => move(i, i + 1)}>Move down</button>
                    <button type="button" className="gp-button" onClick={() => { emit(duplicateBlock(items, i, schema.blocks)); announce(`${labelOf(b)} block duplicated.`); }}>Duplicate</button>
                    <button type="button" className="gp-button gp-button--danger" onClick={() => setRemoving(i)}>Remove</button>
                  </div>
                </div>
              </details>
            </li>
          );
        })}
      </ol>
      {items.length === 0 && <p className="gp-help">No blocks yet.</p>}
      {allowed.length === 1 ? (
        <button ref={addButton} type="button" className="gp-button" aria-invalid={invalid || undefined} onClick={() => add(allowed[0]!)}>Add {allowed[0]!.label || allowed[0]!.type} block</button>
      ) : (
        <button ref={addButton} type="button" className="gp-button" aria-invalid={invalid || undefined} disabled={allowed.length === 0} onClick={() => setAdding(true)}>Add block to {slot.toLowerCase()}</button>
      )}
      <Modal open={adding} title={`Add a block to ${slot.toLowerCase()}`} onClose={(v) => {
        setAdding(false);
        const def = allowed.find((d) => d.type === v);
        if (def) add(def);
      }}>
        <ul className="gp-choices">
          {allowed.map((d, i) => (
            <li key={d.type}>
              <CloseButton value={d.type} className="gp-choice" autoFocusOnOpen={i === 0}>
                {d.label || d.type}
                {d.help && <span className="gp-help"> — {d.help}</span>}
              </CloseButton>
            </li>
          ))}
        </ul>
        <div className="gp-dialog__actions">
          <CloseButton value="">Cancel</CloseButton>
        </div>
      </Modal>
      <Confirm
        open={removing !== null}
        title={`Remove the ${removing === null ? "" : labelOf(items[removing] ?? { id: "", type: "" })} block?`}
        message="The block and everything in it are discarded when you save." confirmLabel="Remove block"
        onClose={(ok) => {
          if (ok && removing !== null) { announce(`${labelOf(items[removing]!)} block removed.`); emit(removeAt(items, removing)); focusAdd(); }
          setRemoving(null);
        }}
      />
    </div>
  );
}

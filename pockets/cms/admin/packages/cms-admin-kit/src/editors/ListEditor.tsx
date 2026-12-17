import { useRef, useState } from "react";
import type { JsonValue } from "@gopernicus/cms-client";
import { useKit, type EditorProps } from "../context.tsx";
import { FieldList } from "../FieldEditor.tsx";
import { Confirm } from "../Modal.tsx";
import { errorsUnder } from "../fieldErrors.ts";
import { canNest, duplicateListItem, insertAt, moveItem, newId, removeAt, type ListItem } from "../tree.ts";
import { useMoveFocus } from "./useMoveFocus.ts";

/** A repeater: items of the field's sub-fields, added, reordered and removed with buttons. */
export function ListEditor({ field, value, onChange, id, depth, errors, invalid }: EditorProps) {
  const { schema, announce } = useKit();
  const items = Array.isArray(value) ? (value as unknown as ListItem[]) : [];
  const fields = field.fields ?? [];
  const label = field.label || field.key;
  const root = useRef<HTMLDivElement>(null);
  const focusMoved = useMoveFocus(root);
  // After a removal the invoking button is gone, so focus goes to the add button.
  const addButton = useRef<HTMLButtonElement>(null);
  const focusAdd = () => requestAnimationFrame(() => addButton.current?.focus());
  const [removing, setRemoving] = useState<number | null>(null);

  const emit = (next: ListItem[]) => onChange(next.length ? (next as unknown as JsonValue) : undefined);
  const setData = (i: number, key: string, v: JsonValue | undefined) => {
    const it = items[i]!;
    const data = { ...(it.data ?? {}) };
    if (v === undefined) delete data[key];
    else data[key] = v;
    emit(items.map((x, j) => (j === i ? { ...x, data } : x)));
  };
  const move = (i: number, to: number) => {
    focusMoved(items[i]!.id, to < i ? "up" : "down");
    emit(moveItem(items, i, to));
    announce(`${label} item moved to position ${to + 1} of ${items.length}.`);
  };

  if (!canNest(depth)) {
    return <p className="gp-error">This list nests too deep to edit here.</p>;
  }
  return (
    <div ref={root} className="gp-list">
      <ol className="gp-items">
        {items.map((it, i) => (
          <li key={it.id} className="gp-item">
            <fieldset>
              <legend>{label} {i + 1}</legend>
              <FieldList fields={fields} values={it.data} onChange={(k, v) => setData(i, k, v)} depth={depth + 1} idPrefix={`${id}-${it.id}`} errors={errorsUnder(errors, it.id)} />
              <div className="gp-actions" aria-label={`${label} ${i + 1} actions`} role="group">
                <button type="button" className="gp-button" data-gp-move={`${it.id}:up`} disabled={i === 0} onClick={() => move(i, i - 1)}>Move up</button>
                <button type="button" className="gp-button" data-gp-move={`${it.id}:down`} disabled={i === items.length - 1} onClick={() => move(i, i + 1)}>Move down</button>
                <button type="button" className="gp-button" onClick={() => { emit(duplicateListItem(items, i, fields, schema.blocks)); announce(`${label} item ${i + 1} duplicated.`); }}>Duplicate</button>
                <button type="button" className="gp-button gp-button--danger" onClick={() => setRemoving(i)}>Remove</button>
              </div>
            </fieldset>
          </li>
        ))}
      </ol>
      <button ref={addButton} type="button" className="gp-button" aria-invalid={invalid || undefined} onClick={() => { emit(insertAt(items, items.length, { id: newId(), data: {} })); announce(`${label} item ${items.length + 1} added.`); }}>
        Add {label.toLowerCase()} item
      </button>
      <Confirm
        open={removing !== null} title={`Remove ${label.toLowerCase()} item ${removing === null ? "" : removing + 1}?`}
        message="Its fields are discarded when you save." confirmLabel="Remove"
        onClose={(ok) => {
          if (ok && removing !== null) { emit(removeAt(items, removing)); announce(`${label} item ${removing + 1} removed.`); focusAdd(); }
          setRemoving(null);
        }}
      />
    </div>
  );
}

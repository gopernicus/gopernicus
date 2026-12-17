// Editors for the single-control kinds: text, number, bool, select, date.

import { useEffect, useState } from "react";
import type { EditorProps } from "../context.tsx";
import { dateToInput, inputToDate, parseNumber } from "../values.ts";

export function TextEditor({ field, value, onChange, id, describedBy, invalid }: EditorProps) {
  return (
    <input
      id={id} type="text" className="gp-input" required={field.required} aria-describedby={describedBy} aria-invalid={invalid === true}
      value={typeof value === "string" ? value : ""}
      onChange={(e) => onChange(e.target.value === "" ? undefined : e.target.value)}
    />
  );
}

export function NumberEditor({ field, value, onChange, id, describedBy, invalid }: EditorProps) {
  const [text, setText] = useState(typeof value === "number" ? String(value) : "");
  useEffect(() => {
    if (parseNumber(text) !== (typeof value === "number" ? value : undefined)) setText(typeof value === "number" ? String(value) : "");
    // Only an outside change resyncs; typing keeps its own text.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value]);
  return (
    <input
      id={id} type="number" inputMode="decimal" className="gp-input gp-input--number" required={field.required} aria-describedby={describedBy} aria-invalid={invalid === true}
      value={text}
      onChange={(e) => { setText(e.target.value); onChange(parseNumber(e.target.value)); }}
    />
  );
}

export function BoolEditor({ value, onChange, id, describedBy, invalid }: EditorProps) {
  return (
    <input id={id} type="checkbox" className="gp-checkbox" aria-describedby={describedBy} aria-invalid={invalid === true}
      checked={value === true} onChange={(e) => onChange(e.target.checked)} />
  );
}

export function SelectEditor({ field, value, onChange, id, describedBy, invalid }: EditorProps) {
  return (
    <select id={id} className="gp-select" required={field.required} aria-describedby={describedBy} aria-invalid={invalid === true}
      value={typeof value === "string" ? value : ""}
      onChange={(e) => onChange(e.target.value === "" ? undefined : e.target.value)}>
      <option value="">—</option>
      {(field.options ?? []).map((o) => <option key={o.value} value={o.value}>{o.label || o.value}</option>)}
    </select>
  );
}

export function DateEditor({ field, value, onChange, id, describedBy, invalid }: EditorProps) {
  // Local text, so a half-typed date (which the input reports as "") does not
  // clear the segments the user is still filling in.
  const [text, setText] = useState(dateToInput(value));
  useEffect(() => {
    if (inputToDate(text) !== (typeof value === "string" && value !== "" ? inputToDate(dateToInput(value)) : undefined)) setText(dateToInput(value));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value]);
  return (
    <input
      id={id} type="datetime-local" className="gp-input" required={field.required} aria-describedby={describedBy} aria-invalid={invalid === true}
      value={text}
      onChange={(e) => { setText(e.target.value); onChange(inputToDate(e.target.value)); }}
    />
  );
}

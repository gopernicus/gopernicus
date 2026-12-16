import type { EditorProps } from "../context.tsx";

/** Shows a value whose kind has no registered editor, read-only. */
export function UnknownEditor({ field, value, id, describedBy }: EditorProps) {
  return (
    <output id={id} className="gp-unknown" aria-describedby={describedBy}>
      <span className="gp-help">No editor for kind “{field.kind}”. The value is kept as is.</span>
      <pre>{value === undefined ? "(empty)" : JSON.stringify(value, null, 2)}</pre>
    </output>
  );
}

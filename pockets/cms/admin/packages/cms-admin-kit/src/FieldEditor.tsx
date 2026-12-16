import type { Field, JsonValue } from "@gopernicus/cms-client";
import { useKit, type EditorDef } from "./context.tsx";
import { UnknownEditor } from "./editors/UnknownEditor.tsx";

export interface FieldEditorProps {
  field: Field;
  value: JsonValue | undefined;
  onChange(value: JsonValue | undefined): void;
  /** Nesting level of list and blocks fields: 1 at the top. */
  depth?: number;
  /** Prefix for DOM ids; nested editors pass their item's id so ids stay unique. */
  idPrefix?: string;
}

const unknownDef: EditorDef = { component: UnknownEditor };

/** Renders one field with its label and help, through the editor registered for its kind. */
export function FieldEditor({ field, value, onChange, depth = 1, idPrefix = "gp" }: FieldEditorProps) {
  const { editors } = useKit();
  const def = editors[field.kind] ?? unknownDef;
  const Editor = def.component;
  const id = `${idPrefix}-${field.key}`;
  const labelId = `${id}-label`;
  const helpId = field.help ? `${id}-help` : undefined;
  const label = (
    <>
      {field.label || field.key}
      {field.required && <span className="gp-required" aria-hidden="true"> *</span>}
    </>
  );
  const help = field.help ? <p id={helpId} className="gp-help">{field.help}</p> : null;
  const editor = <Editor field={field} value={value} onChange={onChange} id={id} labelId={labelId} describedBy={helpId} depth={depth} />;

  if (def.group) {
    return (
      <fieldset className="gp-field gp-field--group" aria-describedby={helpId}>
        <legend id={labelId}>{label}</legend>
        {help}
        {editor}
      </fieldset>
    );
  }
  return (
    <div className="gp-field">
      <label id={labelId} htmlFor={id}>{label}</label>
      {help}
      {editor}
    </div>
  );
}

export interface FieldListProps {
  fields: readonly Field[];
  values: Record<string, JsonValue> | undefined;
  onChange(key: string, value: JsonValue | undefined): void;
  depth?: number;
  idPrefix?: string;
}

/** Renders a set of fields (an entry's, a block's or a list item's). */
export function FieldList({ fields, values, onChange, depth = 1, idPrefix = "gp" }: FieldListProps) {
  return (
    <>
      {fields.map((f) => (
        <FieldEditor key={f.key} field={f} value={values?.[f.key]} onChange={(v) => onChange(f.key, v)} depth={depth} idPrefix={idPrefix} />
      ))}
    </>
  );
}

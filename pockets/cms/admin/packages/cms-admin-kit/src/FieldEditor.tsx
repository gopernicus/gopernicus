import type { Field, JsonValue } from "@gopernicus/cms-client";
import { useKit, type EditorDef } from "./context.tsx";
import { UnknownEditor } from "./editors/UnknownEditor.tsx";
import { errorsUnder, type FieldErrors } from "./fieldErrors.ts";

export interface FieldEditorProps {
  field: Field;
  value: JsonValue | undefined;
  onChange(value: JsonValue | undefined): void;
  /** Nesting level of list and blocks fields: 1 at the top. */
  depth?: number;
  /** Prefix for DOM ids; nested editors pass their item's id so ids stay unique. */
  idPrefix?: string;
  /** The field's own error message: shown under it and linked by aria-describedby; the editor sets aria-invalid. */
  error?: string | undefined;
  /** Errors inside a list or blocks value, keyed by "<itemId>.<path>"; its editor routes them on. */
  errors?: FieldErrors | undefined;
}

const unknownDef: EditorDef = { component: UnknownEditor };

/** Renders one field with its label and help, through the editor registered for its kind. */
export function FieldEditor({ field, value, onChange, depth = 1, idPrefix = "gp", error, errors }: FieldEditorProps) {
  const { editors } = useKit();
  const def = editors[field.kind] ?? unknownDef;
  const Editor = def.component;
  const id = `${idPrefix}-${field.key}`;
  const labelId = `${id}-label`;
  const helpId = field.help ? `${id}-help` : undefined;
  const errorId = error ? `${id}-error` : undefined;
  const describedBy = [helpId, errorId].filter(Boolean).join(" ") || undefined;
  const label = (
    <>
      {field.label || field.key}
      {field.required && <span className="gp-required" aria-hidden="true"> *</span>}
    </>
  );
  const help = field.help ? <p id={helpId} className="gp-help">{field.help}</p> : null;
  const message = error ? <p id={errorId} className="gp-error gp-field__error">{error}</p> : null;
  const editor = (
    <Editor field={field} value={value} onChange={onChange} id={id} labelId={labelId} describedBy={describedBy}
      depth={depth} invalid={!!error} errors={errors} />
  );

  if (def.group) {
    // A group's message sits under its legend, where a long list or block
    // tree cannot push it out of view. aria-invalid is not supported on a
    // group, so the editor sets it on its own control (invalid).
    return (
      <fieldset className="gp-field gp-field--group" aria-describedby={describedBy}>
        <legend id={labelId}>{label}</legend>
        {help}
        {message}
        {editor}
      </fieldset>
    );
  }
  return (
    <div className="gp-field">
      <label id={labelId} htmlFor={id}>{label}</label>
      {help}
      {editor}
      {message}
    </div>
  );
}

export interface FieldListProps {
  fields: readonly Field[];
  values: Record<string, JsonValue> | undefined;
  onChange(key: string, value: JsonValue | undefined): void;
  depth?: number;
  idPrefix?: string;
  /**
   * Error messages keyed by path relative to values: "rating" lands on the
   * rating field, "faq.<itemId>.question" on that FAQ item's question.
   */
  errors?: FieldErrors | undefined;
}

/** Renders a set of fields (an entry's, a block's or a list item's). */
export function FieldList({ fields, values, onChange, depth = 1, idPrefix = "gp", errors }: FieldListProps) {
  return (
    <>
      {fields.map((f) => (
        <FieldEditor key={f.key} field={f} value={values?.[f.key]} onChange={(v) => onChange(f.key, v)} depth={depth} idPrefix={idPrefix}
          error={errors?.[f.key]} errors={errorsUnder(errors, f.key)} />
      ))}
    </>
  );
}

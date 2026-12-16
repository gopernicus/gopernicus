// Form state for one set of field values (an entry's fields, or a block's data).

import type { JsonValue } from "@gopernicus/cms-client";

export type FieldValues = Record<string, JsonValue>;

export interface FieldValuesState {
  initial: FieldValues;
  values: FieldValues;
  dirty: boolean;
}

export type FieldValuesAction =
  | { type: "set"; key: string; value: JsonValue | undefined }
  | { type: "reset"; values: FieldValues };

/** Starts a state from stored values. */
export function initFieldValues(values: FieldValues): FieldValuesState {
  return { initial: values, values, dirty: false };
}

/**
 * Applies one action. Setting undefined removes the key (the server treats an
 * absent field as unset). dirty compares against the values last reset to.
 */
export function fieldValuesReducer(state: FieldValuesState, action: FieldValuesAction): FieldValuesState {
  switch (action.type) {
    case "set": {
      const values = { ...state.values };
      if (action.value === undefined) delete values[action.key];
      else values[action.key] = action.value;
      return { ...state, values, dirty: !sameJson(values, state.initial) };
    }
    case "reset":
      return initFieldValues(action.values);
  }
}

function sameJson(a: unknown, b: unknown): boolean {
  return JSON.stringify(canonical(a)) === JSON.stringify(canonical(b));
}

function canonical(v: unknown): unknown {
  if (Array.isArray(v)) return v.map(canonical);
  if (v && typeof v === "object") {
    return Object.fromEntries(Object.keys(v).sort().map((k) => [k, canonical((v as Record<string, unknown>)[k])]));
  }
  return v;
}

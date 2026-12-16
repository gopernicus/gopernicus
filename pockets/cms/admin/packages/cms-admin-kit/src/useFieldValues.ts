import { useReducer } from "react";
import type { JsonValue } from "@gopernicus/cms-client";
import { fieldValuesReducer, initFieldValues, type FieldValues } from "./state.ts";

/** Form state for a set of field values: the values, a dirty flag, set and reset. */
export function useFieldValues(initial: FieldValues) {
  const [state, dispatch] = useReducer(fieldValuesReducer, initial, initFieldValues);
  return {
    values: state.values,
    dirty: state.dirty,
    set: (key: string, value: JsonValue | undefined) => dispatch({ type: "set", key, value }),
    reset: (values: FieldValues) => dispatch({ type: "reset", values }),
  };
}

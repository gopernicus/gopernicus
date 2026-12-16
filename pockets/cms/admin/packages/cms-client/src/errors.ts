import type { ErrorBody, FieldError } from "./types.ts";

/** A non-2xx answer from the admin API. */
export class CmsApiError extends Error {
  override readonly name = "CmsApiError";
  readonly status: number;
  readonly code: string | undefined;
  /** Per-field validation messages; empty when the server sent none. */
  readonly fields: FieldError[];

  constructor(status: number, body: ErrorBody) {
    super(body.message);
    this.status = status;
    this.code = body.code;
    this.fields = body.fields ?? [];
  }
}

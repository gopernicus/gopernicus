import type { ErrorBody, FieldError } from "./types.ts";

/** A non-2xx answer from the admin API. */
export class CmsApiError extends Error {
  override readonly name = "CmsApiError";
  readonly status: number;
  readonly code: string | undefined;
  /** Per-field validation messages; empty when the server sent none. */
  readonly fields: FieldError[];
  /**
   * The stored draft token on a 409 with code "stale": a write lost to one
   * saved elsewhere. Undefined when there is no draft any more (the server
   * sends the zero instant, 0001-01-01T00:00:00Z) and on other errors.
   */
  readonly currentUpdatedAt: string | undefined;

  constructor(status: number, body: ErrorBody) {
    super(body.message);
    this.status = status;
    this.code = body.code;
    this.fields = body.fields ?? [];
    const current = body.current_updated_at;
    this.currentUpdatedAt = current && !current.startsWith("0001-01-01T00:00:00") ? current : undefined;
  }
}

// Maps a failed save to a message for the form.

import type { FieldError } from "@gopernicus/cms-client";

/** The shape of a CmsApiError, read structurally so the kit needs no runtime import. */
interface ApiErrorLike {
  name: string;
  message: string;
  fields: FieldError[];
}

/**
 * The message to show for a failed save. The server reports a content
 * validation failure as one message naming the path (`field "hero" ...`), so
 * the kit shows it at form level; per-field highlighting needs structured
 * paths from the server.
 */
export function formMessage(err: unknown): string {
  if (isApiError(err)) {
    const fields = err.fields.map((f) => `${f.field}: ${f.message}`);
    return [err.message, ...fields].filter(Boolean).join("\n");
  }
  if (err instanceof Error && err.message) return err.message;
  return "The save failed.";
}

function isApiError(err: unknown): err is ApiErrorLike {
  return err instanceof Error && err.name === "CmsApiError" && Array.isArray((err as Partial<ApiErrorLike>).fields);
}

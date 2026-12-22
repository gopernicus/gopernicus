// Create an entry from a title alone: the draft is made only when the editor
// asks for it, then the editor opens on it, so no empty entries are left behind.

import { useRef, useState } from "react";
import { formMessage } from "@gopernicus/cms-admin-kit";
import { statusOf } from "../boot.ts";
import { editableType, ScreenTitle, SessionEnded, useAdmin } from "../context.tsx";
import { sentence, titleSlug } from "../entryForm.ts";
import { useRouter } from "../router.tsx";
import { routePath } from "../routes.ts";

export function NewEntry({ type }: { type: string }) {
  const { client, schema, setCreatedSlug } = useAdmin();
  const { navigate, href } = useRouter();
  const ct = editableType(schema, type)!;
  const singular = (ct.singular || ct.slug).toLowerCase();
  const [title, setTitle] = useState("");
  const [titleError, setTitleError] = useState("");
  const [formError, setFormError] = useState("");
  const [sessionEnded, setSessionEnded] = useState(false);
  const [busy, setBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);

  async function create() {
    if (busy) return;
    if (!title.trim()) {
      setTitleError("Enter a title.");
      input.current?.focus();
      return;
    }
    setBusy(true);
    setFormError("");
    setSessionEnded(false);
    try {
      const e = await client.entries.create({ type, title: title.trim(), status: "draft" });
      // The editor explains when the server used a fallback or moved a slug.
      const guessed = titleSlug(title);
      setCreatedSlug(e.slug !== guessed ? { id: e.id, slug: e.slug, usedTypeSlug: guessed === "" } : null);
      navigate(routePath({ name: "edit", type, id: e.id }), { replace: true, force: true });
    } catch (err) {
      setBusy(false);
      const status = statusOf(err);
      const fields = (err as { fields?: { field: string; message: string }[] }).fields ?? [];
      const onTitle = fields.find((f) => f.field === "title" || f.field === "slug");
      if (status === 401) {
        setSessionEnded(true);
      } else if (onTitle) {
        // Slugs come from titles, so a slug the server could not place is the title's problem.
        setTitleError(sentence("Title", onTitle.message));
        input.current?.focus();
      } else {
        setFormError(status === 403 ? `You can't create ${ct.plural.toLowerCase()}: ${formMessage(err)}` : `Couldn't create the ${singular}: ${formMessage(err)}`);
      }
    }
  }

  const errorId = "gp-new-title-error";
  return (
    <>
      <ScreenTitle>{`New ${singular}`}</ScreenTitle>
      <form className="gp-admin__new" noValidate onSubmit={(e) => { e.preventDefault(); void create(); }}>
        {(formError || sessionEnded) && <p className="gp-error" role="alert">{sessionEnded ? <SessionEnded /> : formError}</p>}
        <div className="gp-field">
          <label htmlFor="gp-new-title">Title <span className="gp-required" aria-hidden="true">*</span></label>
          <p id="gp-new-title-help" className="gp-help">The URL slug is made from the title, with a number added if another entry uses it. You can edit everything else next.</p>
          <input ref={input} id="gp-new-title" type="text" className="gp-input gp-admin__title-input" required autoComplete="off"
            aria-invalid={titleError !== ""} aria-describedby={["gp-new-title-help", titleError ? errorId : ""].filter(Boolean).join(" ")}
            value={title} onChange={(e) => { setTitle(e.target.value); setTitleError(""); }} />
          {titleError && <p id={errorId} className="gp-error">{titleError}</p>}
        </div>
        <div className="gp-actions">
          <button type="submit" className="gp-button gp-button--primary" aria-busy={busy}>Create {singular}</button>
          <a className="gp-button" href={href(routePath({ name: "list", type }))}>Cancel</a>
        </div>
      </form>
    </>
  );
}

// The rich-text editor: TipTap configured down to the server's allowlist
// (pockets/cms/domain/content/richtext): headings 2–4, bullet and ordered
// lists, blockquote, rule, hard break; bold, italic, link. Code, strike and
// underline are off. injectCSS is off, so the editor adds no <style> and the
// admin's CSP keeps style-src 'self'.

import { useEffect, useState } from "react";
import { EditorContent, useEditor, useEditorState, type Editor } from "@tiptap/react";
import StarterKit from "@tiptap/starter-kit";
import Link from "@tiptap/extension-link";
import type { JsonValue } from "@gopernicus/cms-client";
import type { EditorProps } from "../context.tsx";
import { CloseButton, Modal, useModalClose } from "../Modal.tsx";
import { asDoc, cleanDoc, HEADING_LEVELS, safeHref } from "../richtext.ts";

/** Link with the server's internal-link attribute and URL rule. */
const CmsLink = Link.extend({
  addAttributes() {
    return {
      ...this.parent?.(),
      entryID: {
        default: null,
        parseHTML: (el: HTMLElement) => el.getAttribute("data-entry-id"),
        renderHTML: (attrs: Record<string, unknown>) => (attrs["entryID"] ? { "data-entry-id": attrs["entryID"] } : {}),
      },
    };
  },
}).configure({
  openOnClick: false,
  autolink: false,
  HTMLAttributes: { target: null, rel: null },
  isAllowedUri: (url) => safeHref(url),
});

export function RichTextEditor({ value, onChange, id, labelId, describedBy, invalid }: EditorProps) {
  const [linking, setLinking] = useState(false);
  const surface = (): Record<string, string> => ({
    id,
    class: "gp-richtext__surface",
    role: "textbox",
    "aria-multiline": "true",
    "aria-labelledby": labelId,
    "aria-invalid": String(invalid === true),
    ...(describedBy ? { "aria-describedby": describedBy } : {}),
  });
  const editor = useEditor({
    extensions: [
      StarterKit.configure({
        code: false, codeBlock: false, strike: false, underline: false, link: false,
        heading: { levels: [...HEADING_LEVELS] },
      }),
      CmsLink,
    ],
    content: asDoc(value),
    injectCSS: false,
    immediatelyRender: true,
    editorProps: { attributes: surface() },
    onUpdate: ({ editor: e }) => onChange(e.isEmpty ? undefined : (cleanDoc(e.getJSON() as JsonValue))),
  });
  // The surface's attributes are read when the editor is made; an error that
  // comes or goes later updates them in place.
  useEffect(() => {
    if (!editor.isDestroyed) editor.setOptions({ editorProps: { attributes: surface() } });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [editor, invalid, describedBy]);

  return (
    <div className="gp-richtext">
      <Toolbar editor={editor} labelId={labelId} onLink={() => setLinking(true)} />
      <EditorContent editor={editor} />
      <LinkDialog editor={editor} open={linking} onClose={() => { setLinking(false); editor.commands.focus(); }} />
    </div>
  );
}

function Toolbar({ editor, labelId, onLink }: { editor: Editor; labelId: string; onLink(): void }) {
  const s = useEditorState({
    editor,
    selector: ({ editor: e }) => ({
      bold: e.isActive("bold"), italic: e.isActive("italic"), link: e.isActive("link"),
      h2: e.isActive("heading", { level: 2 }), h3: e.isActive("heading", { level: 3 }), h4: e.isActive("heading", { level: 4 }),
      bullet: e.isActive("bulletList"), ordered: e.isActive("orderedList"), quote: e.isActive("blockquote"),
    }),
  });
  const chain = () => editor.chain().focus();
  const b = (label: string, pressed: boolean | undefined, run: () => void) => (
    <button type="button" className="gp-tool" aria-pressed={pressed} onMouseDown={(e) => e.preventDefault()} onClick={run}>{label}</button>
  );
  return (
    <div className="gp-toolbar" role="toolbar" aria-labelledby={labelId}>
      {b("Bold", s.bold, () => chain().toggleBold().run())}
      {b("Italic", s.italic, () => chain().toggleItalic().run())}
      {b("Heading 2", s.h2, () => chain().toggleHeading({ level: 2 }).run())}
      {b("Heading 3", s.h3, () => chain().toggleHeading({ level: 3 }).run())}
      {b("Heading 4", s.h4, () => chain().toggleHeading({ level: 4 }).run())}
      {b("Bulleted list", s.bullet, () => chain().toggleBulletList().run())}
      {b("Numbered list", s.ordered, () => chain().toggleOrderedList().run())}
      {b("Quote", s.quote, () => chain().toggleBlockquote().run())}
      {b("Divider", undefined, () => chain().setHorizontalRule().run())}
      {b(s.link ? "Edit link" : "Link", s.link, onLink)}
      {s.link && b("Remove link", undefined, () => chain().extendMarkRange("link").unsetLink().run())}
    </div>
  );
}

function LinkDialog({ editor, open, onClose }: { editor: Editor; open: boolean; onClose(): void }) {
  const current = (editor.getAttributes("link")["href"] as string | undefined) ?? "";
  return (
    <Modal open={open} title={current ? "Edit link" : "Add link"} onClose={onClose}>
      <LinkForm key={String(open)} initial={current} onApply={(href) => {
        editor.chain().focus().extendMarkRange("link").setLink({ href }).run();
      }} />
    </Modal>
  );
}

function LinkForm({ initial, onApply }: { initial: string; onApply(href: string): void }) {
  const [href, setHref] = useState(initial);
  const close = useModalClose();
  const bad = href !== "" && !safeHref(href);
  const apply = () => {
    if (!safeHref(href)) return;
    onApply(href);
    close("apply");
  };
  return (
    <>
      <div className="gp-field">
        <label htmlFor="gp-link-href">URL</label>
        <input id="gp-link-href" type="text" inputMode="url" className="gp-input" data-autofocus="" value={href}
          aria-invalid={bad} aria-describedby={bad ? "gp-link-href-error" : undefined}
          onChange={(e) => setHref(e.target.value)} onKeyDown={(e) => { if (e.key === "Enter") apply(); }} />
        {bad && <p id="gp-link-href-error" className="gp-error">Use a path starting with /, a #fragment, or an http(s), mailto: or tel: URL.</p>}
      </div>
      <div className="gp-dialog__actions">
        <button type="button" className="gp-button gp-button--primary" onClick={apply}>Apply</button>
        <CloseButton value="">Cancel</CloseButton>
      </div>
    </>
  );
}

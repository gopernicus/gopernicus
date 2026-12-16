// The kit's browser harness: one page, served by cms.AdminHandler from the
// examples/minimal kit demo (CMS_KIT_DEMO=1), that edits a "showcase" entry
// with every core editor and saves it through @gopernicus/cms-client to the
// real admin API. Not shipped; built by e2e/build.mjs.

import { StrictMode, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { createClient, type Entry, type Schema } from "@gopernicus/cms-client";
import { coreEditors, FieldList, formMessage, KitProvider, useFieldValues } from "../src/index.ts";

declare global {
  interface Window { cspViolations: string[] }
}
window.cspViolations = [];
document.addEventListener("securitypolicyviolation", (e) => window.cspViolations.push(`${e.violatedDirective} ${e.blockedURI}`));

const client = createClient({ baseUrl: "/studio/api" });

function App() {
  const [schema, setSchema] = useState<Schema | null>(null);
  const [error, setError] = useState("");
  useEffect(() => { client.schema().then(setSchema, (e: unknown) => setError(formMessage(e))); }, []);
  if (error) return <p role="alert">{error}</p>;
  if (!schema) return <p>Loading…</p>;
  return (
    <KitProvider client={client} schema={schema} editors={coreEditors}>
      <ShowcaseForm schema={schema} />
    </KitProvider>
  );
}

function ShowcaseForm({ schema }: { schema: Schema }) {
  const type = schema.types.find((t) => t.slug === "showcase");
  const form = useFieldValues({});
  const [title, setTitle] = useState("Kit showcase");
  const [saved, setSaved] = useState<Entry | null>(null);
  const [status, setStatus] = useState("");
  const [generation, setGeneration] = useState(0);
  if (!type) return <p role="alert">The server has no showcase type: run examples/minimal with CMS_KIT_DEMO=1.</p>;

  async function save() {
    setStatus("Saving…");
    try {
      const input = { title, fields: form.values };
      const e = saved ? await client.entries.update(saved.id, input) : await client.entries.create({ type: "showcase", ...input });
      setSaved(e);
      setStatus(`Saved ${e.id}`);
    } catch (err) {
      setStatus(`Save failed: ${formMessage(err)}`);
    }
  }

  async function reload() {
    if (!saved) return;
    const e = await client.entries.get(saved.id);
    setSaved(e);
    form.reset(e.fields);
    setGeneration((g) => g + 1); // remount the editors so they show the stored values
    setStatus(`Reloaded ${e.id}`);
  }

  return (
    <main className="gp-kit">
      <h1>Showcase</h1>
      <form onSubmit={(e) => { e.preventDefault(); void save(); }}>
        <div className="gp-field">
          <label htmlFor="title">Title</label>
          <input id="title" className="gp-input" value={title} onChange={(e) => setTitle(e.target.value)} />
        </div>
        <FieldList key={generation} fields={type.fields} values={form.values} onChange={form.set} />
        <div className="gp-actions">
          <button type="submit" className="gp-button gp-button--primary">Save</button>
          <button type="button" className="gp-button" disabled={!saved} onClick={() => void reload()}>Reload from server</button>
          <span>{form.dirty ? "Unsaved changes" : "No changes"}</span>
        </div>
      </form>
      <output data-testid="save-status">{status}</output>
      <pre data-testid="values-json" hidden>{JSON.stringify(form.values)}</pre>
      <pre data-testid="saved-json">{saved ? JSON.stringify(saved.fields) : ""}</pre>
    </main>
  );
}

createRoot(document.getElementById("root")!).render(<StrictMode><App /></StrictMode>);

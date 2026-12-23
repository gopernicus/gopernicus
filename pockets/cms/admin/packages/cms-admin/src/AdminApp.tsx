// The stock admin app: start-up (schema, contract check, sign-in), the shell
// (brand, grouped navigation, main region) and the route switch.

import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { compareContract, CLIENT_CONTRACT, createClient, type Client, type Schema } from "@gopernicus/cms-client";
import { coreEditors, KitProvider, type EditorRegistry } from "@gopernicus/cms-admin-kit";
import { classifyFailure, contractNotice, defaultPreviewBase, loginHref, type BootFailure, type ContractNotice } from "./boot.ts";
import { AdminContext, editableType, settingsType, useAdmin, type AdminContextValue, type CreatedSlug } from "./context.tsx";
import { RouterProvider, useRouter } from "./router.tsx";
import { matchRoute, normalizeBase, routePath } from "./routes.ts";
import { EntryEditor } from "./screens/EntryEditor.tsx";
import { EntryList } from "./screens/EntryList.tsx";
import { Home } from "./screens/Home.tsx";
import { Media } from "./screens/Media.tsx";
import { NewEntry } from "./screens/NewEntry.tsx";
import { NotFound } from "./screens/NotFound.tsx";
import { SettingsEditor } from "./screens/SettingsEditor.tsx";
import { Tags } from "./screens/Tags.tsx";

/** The host's brand on the admin. */
export interface Branding {
  /** The admin's name, in the header and document titles; default "Content admin". */
  name?: string;
  /** A same-origin logo URL (the admin's CSP allows images from its own origin only). */
  logoUrl?: string;
  /** The accent color, any CSS color; sets --gp-accent. */
  accent?: string;
}

export interface AdminOptions {
  /** The URL path the admin is served at, fixed when the host builds it; default "/admin". */
  basePath?: string;
  /** Where the admin JSON API lives; default basePath + "/api". */
  apiBase?: string;
  /**
   * Where the entry preview lives ({previewBase}/{id}); default the schema's
   * capabilities.preview_path, the path the cms mounted it at, or, from an
   * older server, apiBase with its trailing "/api" replaced by "/preview".
   * Set it when the browser reaches the cms under another path than the cms
   * mounted (a proxy, or a pockets.PrefixRegistrar prefix).
   */
  previewBase?: string;
  /** Where a 401 sends the editor; return_to carries the path they were on. Unset shows a signed-out screen. */
  loginUrl?: string;
  branding?: Branding;
  /** Field kind → editor; default the kit's coreEditors. */
  editors?: EditorRegistry;
}

export interface AdminAppProps extends AdminOptions {
  /** A ready-made client, for tests and hosts that wrap fetch. Default: createClient({ baseUrl: apiBase }). */
  client?: Client;
}

type Boot =
  | { kind: "loading" }
  | { kind: "ready"; schema: Schema; notice: ContractNotice }
  | BootFailure;

/** The admin as a component. createAdmin(options).mount(el) renders it. */
export function AdminApp(props: AdminAppProps) {
  const base = normalizeBase(props.basePath ?? "/admin");
  return (
    <RouterProvider base={base}>
      <App {...props} base={base} />
    </RouterProvider>
  );
}

function App({ base, apiBase, previewBase, loginUrl, branding, editors, client: given }: AdminAppProps & { base: string }) {
  const name = branding?.name || "Content admin";
  const [boot, setBoot] = useState<Boot>({ kind: "loading" });
  const [notice, setNotice] = useState<string | null>(null);
  const [createdSlug, setCreatedSlug] = useState<CreatedSlug | null>(null);
  const [attempt, setAttempt] = useState(0);

  // Only a failed start-up signs the app out. A 401 on an action leaves the
  // screen (and its unsaved edits) in place; the screen says so in place.
  const client = useMemo(() => given ?? createClient({ baseUrl: apiBase ?? base + "/api" }), [given, apiBase, base]);

  useEffect(() => {
    let live = true;
    setBoot({ kind: "loading" });
    client.schema().then(
      (schema) => live && setBoot({ kind: "ready", schema, notice: contractNotice(compareContract(schema.contract), schema.contract, CLIENT_CONTRACT) }),
      (err: unknown) => live && setBoot(classifyFailure(err)),
    );
    return () => { live = false; };
  }, [client, attempt]);

  // Signed out: go to the host's login page, which returns here.
  useEffect(() => {
    if (boot.kind === "signedOut" && loginUrl) {
      window.location.assign(loginHref(loginUrl, window.location.pathname + window.location.search, window.location.origin));
    }
  }, [boot.kind, loginUrl]);

  const ctx = useMemo<AdminContextValue | null>(() => boot.kind === "ready"
    ? {
        client, schema: boot.schema, name, loginUrl, notice, setNotice, createdSlug, setCreatedSlug,
        previewBase: previewBase ?? boot.schema.capabilities.preview_path ?? defaultPreviewBase(apiBase ?? base + "/api"),
      }
    : null, [boot, client, name, loginUrl, previewBase, apiBase, base, notice, createdSlug]);

  return (
    <Shell branding={branding} name={name} schema={boot.kind === "ready" && boot.notice.kind !== "block" ? boot.schema : null}>
      {boot.kind === "loading" && <Blocking title="Loading…" name={name} />}
      {boot.kind === "signedOut" && (
        <Blocking title="You're signed out" name={name}>
          {loginUrl ? <p>Taking you to sign in…</p> : <p>Your session ended. Sign in again, then reload this page.</p>}
        </Blocking>
      )}
      {boot.kind === "denied" && (
        <Blocking title="You don't have access" name={name}>
          <p>Your account can't use this admin. Ask an administrator for access.</p>
          <p className="gp-help">{boot.message}</p>
        </Blocking>
      )}
      {boot.kind === "error" && (
        <Blocking title="The admin couldn't load" name={name}>
          <p className="gp-error">{boot.message}</p>
          <button type="button" className="gp-button gp-button--primary" onClick={() => setAttempt((a) => a + 1)}>Retry</button>
        </Blocking>
      )}
      {boot.kind === "ready" && boot.notice.kind === "block" && (
        <Blocking title="This admin doesn't match the server" name={name}>
          <p>
            The server speaks admin API contract <strong>{boot.notice.server}</strong>; this admin was built for
            contract <strong>{boot.notice.client}</strong>. Update the admin package to one built for
            contract {boot.notice.server}.
          </p>
        </Blocking>
      )}
      {ctx && boot.kind === "ready" && boot.notice.kind !== "block" && (
        <AdminContext.Provider value={ctx}>
          <KitProvider client={client} schema={boot.schema} editors={editors ?? coreEditors}>
            {boot.notice.kind === "warn" && (
              <p className="gp-admin__warning" role="note">
                This admin was built for API contract {boot.notice.client}; the server speaks {boot.notice.server}.
                It keeps working, but newer features may be missing. Update the admin package.
              </p>
            )}
            <Screens />
          </KitProvider>
        </AdminContext.Provider>
      )}
    </Shell>
  );
}

function Screens() {
  const { path } = useRouter();
  const { schema } = useAdmin();
  const route = matchRoute(path);
  // A key per path remounts the screen, so its state and title focus start fresh.
  switch (route.name) {
    case "home":
      return <Home key={path} />;
    case "list":
      return editableType(schema, route.type) ? <EntryList key={path} type={route.type} /> : <NotFound key={path} />;
    case "new":
      return editableType(schema, route.type) ? <NewEntry key={path} type={route.type} /> : <NotFound key={path} />;
    case "edit":
      return editableType(schema, route.type) ? <EntryEditor key={path} type={route.type} id={route.id} /> : <NotFound key={path} />;
    case "settings":
      return settingsType(schema, route.type) ? <SettingsEditor key={path} type={route.type} /> : <NotFound key={path} />;
    case "media":
      return <Media key={path} />;
    case "tags":
      return <Tags key={path} />;
    // Reserved for screens still to come: Not found until each is built.
    case "menus":
    case "menu":
    case "inquiries":
    case "inquiry":
    case "plugin":
    case "notFound":
      return <NotFound key={path} />;
  }
}

function Shell({ branding, name, schema, children }: {
  branding: Branding | undefined; name: string; schema: Schema | null; children: ReactNode;
}) {
  const { path, href, onClick } = useRouter();
  const root = useRef<HTMLDivElement>(null);
  const accent = branding?.accent;
  // A custom property set through the CSSOM, not a style attribute: the
  // admin's CSP (style-src 'self') refuses inline styles.
  useLayoutEffect(() => {
    const el = root.current;
    if (!el) return;
    if (accent && CSS.supports("color", accent)) el.style.setProperty("--gp-accent", accent);
    else el.style.removeProperty("--gp-accent");
  }, [accent]);
  const current = matchRoute(path);
  const activeType = current.name === "list" || current.name === "new" || current.name === "edit" ? current.type : "";
  const types = schema?.types.filter((t) => !t.singleton) ?? [];
  const singletons = schema?.types.filter((t) => t.singleton) ?? [];
  const activeSettings = current.name === "settings" ? current.type : "";
  const contentNav = useId();
  const settingsNav = useId();
  return (
    // Link clicks bubble here, where the router takes over in-app ones.
    // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions
    <div ref={root} className="gp-admin gp-kit" onClick={onClick}>
      <a className="gp-admin__skip" href="#gp-main">Skip to content</a>
      <header className="gp-admin__header">
        <a className="gp-admin__brand" href={href("/")}>
          {branding?.logoUrl && <img src={branding.logoUrl} alt="" className="gp-admin__logo" />}
          <span>{name}</span>
        </a>
      </header>
      <div className="gp-admin__body">
        {schema && (
          // One landmark, a labelled list per group, then the fixed screens.
          // Menus and Inquiries join as their screens are built; a screen not
          // built yet has no item.
          <nav className="gp-admin__nav" aria-label="Admin">
            {types.length > 0 && (
              <>
                <h2 id={contentNav} className="gp-admin__nav-group">Content</h2>
                <ul aria-labelledby={contentNav}>
                  {types.map((t) => (
                    <li key={t.slug}>
                      <a href={href(routePath({ name: "list", type: t.slug }))} aria-current={t.slug === activeType ? "page" : undefined}>
                        {t.plural || t.slug}
                      </a>
                    </li>
                  ))}
                </ul>
              </>
            )}
            {singletons.length > 0 && (
              <>
                <h2 id={settingsNav} className="gp-admin__nav-group">Settings</h2>
                <ul aria-labelledby={settingsNav}>
                  {singletons.map((t) => (
                    <li key={t.slug}>
                      <a href={href(routePath({ name: "settings", type: t.slug }))} aria-current={t.slug === activeSettings ? "page" : undefined}>
                        {t.singular || t.slug}
                      </a>
                    </li>
                  ))}
                </ul>
              </>
            )}
            <ul className="gp-admin__nav-fixed">
              <li>
                <a href={href(routePath({ name: "media" }))} aria-current={current.name === "media" ? "page" : undefined}>Media</a>
              </li>
              <li>
                <a href={href(routePath({ name: "tags" }))} aria-current={current.name === "tags" ? "page" : undefined}>Tags</a>
              </li>
            </ul>
          </nav>
        )}
        <main id="gp-main" className="gp-admin__main" tabIndex={-1}>
          {children}
        </main>
      </div>
    </div>
  );
}

/** A whole-app screen: start-up, sign-in, access and contract states. */
function Blocking({ title, name, children }: { title: string; name: string; children?: ReactNode }) {
  useEffect(() => { document.title = `${title} · ${name}`; }, [title, name]);
  return (
    <div className="gp-admin__blocking">
      <h1 className="gp-admin__title">{title}</h1>
      {children}
    </div>
  );
}

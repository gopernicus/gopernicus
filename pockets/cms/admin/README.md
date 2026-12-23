# cms admin packages

The source of the `@gopernicus` cms admin packages, a pnpm workspace. It is not
a Go module. Hosts install the published packages from npm with any package
manager; this workspace is where they are written and tested.

| Package | What it is |
|---|---|
| [`@gopernicus/cms-client`](packages/cms-client) | Typed client for the cms admin JSON API, with the contract check. No React. |
| [`@gopernicus/cms-admin-kit`](packages/cms-admin-kit) | React field editors for every core kind, the block tree, and `kit.css`. React 19 and TipTap 3 are peers. |
| [`@gopernicus/cms-admin`](packages/cms-admin) | The stock admin app: `createAdmin({ basePath, apiBase, loginUrl, branding }).mount(el)` or `<AdminApp>`, with the entry list, create, editor (Save, Publish, field errors) and `admin.css`. React 19 and the kit are peers. |

```sh
pnpm install
pnpm typecheck
pnpm test
pnpm build
```

Node 22.18 or newer runs the tests directly from TypeScript, with no test
framework. Shipped front-end code follows the browser-support policy in the
repository's `CLAUDE.md`. Dependency versions are pinned exactly; peer
dependencies are ranges, so hosts choose their own React 19 and TipTap 3.

The kit's browser leg (Playwright and axe in Chromium, Firefox and WebKit)
needs Go: it starts `examples/minimal` with `CMS_KIT_DEMO=1`, which serves the
harness through `cms.AdminHandler` under the admin CSP and saves through the
real admin API. It is not part of `pnpm test`:

```sh
cd packages/cms-admin-kit
pnpm exec playwright install chromium firefox webkit
pnpm e2e
```

## Using `@gopernicus/cms-admin`

The client, the kit and React are peers, so the host installs them beside the
admin (with TipTap 3, the kit's peer):

```sh
npm install @gopernicus/cms-admin @gopernicus/cms-admin-kit @gopernicus/cms-client \
  react react-dom @tiptap/core @tiptap/pm @tiptap/react @tiptap/starter-kit @tiptap/extension-link
```

The host's entry module mounts it, and its page links `kit.css` then
`admin.css`. The base path is fixed when the host builds the admin:

```ts
import { createAdmin } from "@gopernicus/cms-admin";

createAdmin({ basePath: "/admin", loginUrl: "/login" }).mount(document.getElementById("root")!);
```

- `apiBase` defaults to `basePath + "/api"`.
- `previewBase` (the entry preview, `{previewBase}/{id}`) defaults to the
  schema's `capabilities.preview_path`, where the cms mounted the preview
  (from a server before contract 0.6, `apiBase` with its trailing `/api`
  replaced by `/preview`). Set it when the browser reaches the cms under
  another path than the one it mounted at: a proxy, or a host that mounts the
  pocket under a `pockets.PrefixRegistrar` prefix.
- The preview frame runs no scripts, so once focus is inside the framed
  page Escape goes to that page and the dialog stays open, in every engine.
  The dialog's Close button stays visible at the top; Shift+Tab reaches it.
- Entry and list-row `url`s (contract 0.6), which "View on site" links to,
  are the live public paths relative to the cms mount. A host that mounts the
  pocket under a `pockets.PrefixRegistrar` prefix gets paths without that
  prefix (the documented `PrefixRegistrar` limitation), so the link misses
  the page there.
- A 401 when the admin starts sends the editor to `loginUrl` with
  `?return_to=<path>`. With `loginUrl` unset, the admin shows a "You're signed
  out" screen asking the editor to sign in again and reload.
- A 401 on an action (Save, Publish, Delete) never leaves the screen: the
  edits stay, the message says the session ended, and a sign-in link (when
  `loginUrl` is set) opens in a new tab so the editor can retry.
- A 403 is never a login: on start-up it is a "You don't have access" screen,
  on an action its message shows in place.
- The cms serves its own routes at `{basePath}/api` and `{basePath}/preview`.
  Content types live under `/content` and `/settings`, so any type slug works
  beside them and beside the fixed screens.
- Entry slugs are unique across every content type. A new entry whose
  title's slug is taken or reserved is saved with a free `-2`, `-3`, … suffix,
  and the editor says so by the slug field ("Saved as `x-2`"); a slug typed
  into the editor that is taken or reserved is refused on the field. A draft
  entry holds its slug as a published one does, and every singleton type's
  slug is reserved.

### Screens

Paths are relative to `basePath`. A screen not built yet has no navigation
item and its path shows Not found; the path is reserved all the same. Paths
outside this table (including the pre-`/content` `/{type}` paths) show Not
found, with no redirect.

| Path | Screen |
|---|---|
| `/` | Home: every content type, with its list and a new entry |
| `/content/{type}` | The type's entries: search (`q`, the live title only), status and the orders the schema offers (the first is the server's default), kept in the URL query so Back restores them; "Load more"; "View on site" on a published row with a public URL. With a working copy, a row with a saved draft is marked "Pending changes" and its Updated time is the draft's (a never-published entry lists under its working title), and the status filter's "Pending changes" lists those entries, newest draft first, with search and order hidden; choosing it clears search and order, and leaving it does not restore them (contract 0.7) |
| `/content/{type}/new` | Create an entry from a title |
| `/content/{type}/{id}` | The entry editor: autosave (the delay before a save shows quietly, unannounced), Publish, a full-size preview dialog (after any pending autosave lands, and not while the editor is stale or a save was refused; Reload, Close or Escape), "View on site" for a published entry (with pending changes it notes the link shows the live page), delete; tags ticked in the sidebar, and "Add tag" makes one in place |
| `/settings/{type}` | A singleton type's settings: its fields only, no preview (a singleton has no page), and a note that changes show on every page once published. Before the entry exists the first action, Publish, creates it published; after that edits autosave as a draft, with Publish changes and Discard changes, and an edit saved in another tab opens the stale dialog. Enter in a field never publishes. If another tab or editor published the settings first, this tab's typed values show for copying before "Load the latest". Without a working copy, Save (or Enter) writes it live, the first save included. A singleton is never unpublished (contract 0.9) |
| `/media` | The media library: every file newest first (a thumbnail for an image, a file badge otherwise), a filename search (`q`, in the URL query), "Load more". "Choose files" queues one or more files, which upload one at a time, each row waiting (Cancel), uploading, done or failed (Retry); a file the server would refuse (empty, over `capabilities.upload.max_bytes`, or a type outside `allowed_types`) fails on its row without being sent. A done image row has its alt text in place. Leaving asks while files wait; a 401 stops the queue and keeps the rows. A file opens in a dialog: alt text, Copy URL (the absolute address; a read-only field when the browser refuses the clipboard), and Delete, which asks first: entries using the file show nothing in its place (contract 0.8) |
| `/tags` | Tags: add, rename, edit the slug (it moves the tag's public URL, `/tag/{slug}`), delete |
| `/menus`, `/menus/{id}` | Menus (reserved; not built) |
| `/inquiries`, `/inquiries/{id}` | Inquiries (reserved; not built) |
| `/plugins/{name}/…` | Plugin screens (reserved) |

The navigation groups the screens: Content (the non-singleton types), then
Settings (the singleton types, each by its singular name), Media, Tags, Menus
and Inquiries as each screen is built. The current item carries
`aria-current="page"`.

### Adding a Settings screen

A singleton content type gets its own screen at `/settings/{type}` and a
Settings nav item; nothing in the admin is configured.

1. Register a singleton type with the fields an editor sets:

   ```go
   var settingsType = content.ContentType{
   	Slug: "settings", Singular: "Site settings", Plural: "Site settings", Singleton: true,
   	Fields: []content.FieldDef{{Key: "tagline", Label: "Tagline", Kind: content.KindText}},
   }
   ```

2. Pass it in `cms.Config.Types` and name it in `cms.Config.SettingsType`, so
   every public page carries its entry as `Page.Settings`. `Register` refuses
   a `SettingsType` that is not a registered singleton, and warns at boot about
   a singleton no `SettingsType` reads (editable, but no page sees it).
3. Render a field in the theme, for example in `layout.html`:

   ```html
   {{with .Settings.Fields.String "tagline"}}<p class="site-tagline">{{.}}</p>{{end}}
   ```

With a working copy wired, `PUT singletons/{type}` only creates the entry
(contract 0.9): once it exists it no longer edits live, and answers a 409,
code `already_exists`. The body is checked first, so a bad body gets its 400
before the 409. The stock admin's settings screen edits through the draft and
publish routes only. `PUT entries/{id}` still edits any entry live, a
singleton included. `examples/cms` does exactly this.

## Browser tests

The admin's browser leg starts `examples/cms` on a fresh local libsql file
(migrations first), with `CMS_ADMIN_PATH=studio`, `CMS_ADMIN_SHOWCASE=1` (a
type with a field of every core kind) and `CMS_ADMIN_DIST` pointing at the
bundle `e2e/build.mjs` writes for the base path `/studio`. It covers list,
create, every field kind, save, reload, publish, the public page, a
server-side field error, delete, pending changes (the row mark, the working
title, the filter and its paging), tags (add, rename, slug, delete, and "Add tag"
in the editor), media (a keyboard upload of two files with alt text in place,
the image picker, paging and search, a 400 and a 413 on their rows, the detail
dialog, Copy URL and its fallback, and delete), settings (the first Publish,
an autosaved draft, Publish changes shown on public pages, Discard, a second
tab's edit raising the stale dialog, settings published elsewhere before the
first Publish, and, on a second server started with
`CMS_ADMIN_NO_WORKING_COPY=1`, the live Save), the preview dialog (full viewport at 390 px too, Escape and
Close returning focus), "View on site", a silent status region while typing,
a keyboard-only pass, axe on every screen and the CSP:

```sh
cd packages/cms-admin
pnpm exec playwright install chromium firefox webkit
pnpm e2e
```

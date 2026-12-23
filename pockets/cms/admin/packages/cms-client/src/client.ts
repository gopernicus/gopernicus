import { CLIENT_CONTRACT, compareContract, type ContractFit } from "./contract.ts";
import { CmsApiError } from "./errors.ts";
import type {
  Asset,
  Draft,
  Entry,
  EntryInput,
  EntryListStatus,
  EntrySummary,
  ErrorBody,
  Inquiry,
  Items,
  Menu,
  MenuDetail,
  MenuItem,
  MenuItemInput,
  Page,
  Schema,
  Term,
  TermInput,
} from "./types.ts";

/** The path the admin API mounts at when the host keeps the default admin path. */
export const DEFAULT_BASE_URL = "/admin/api";

export interface ClientOptions {
  /** Where the admin API lives; default "/admin/api". No trailing slash needed. */
  baseUrl?: string;
  /** The fetch to use; default globalThis.fetch. */
  fetch?: typeof fetch;
  /**
   * Called on a 401 or 403, before the request rejects, so the admin can
   * send the editor to log in. The error still rejects.
   */
  onUnauthorized?: (error: CmsApiError) => void;
}

export interface EntryListQuery {
  /** The content type's slug. Required: the server lists one type at a time. */
  type: string;
  status?: EntryListStatus;
  /** Case-insensitive search of the live title only, never a working copy's. Not with status "pending". */
  q?: string;
  /** "field" or "field:asc|desc", from the server's allow-list. Not with status "pending". */
  order?: string;
  cursor?: string;
  limit?: number;
}

export interface MediaListQuery {
  /** Case-insensitive literal search of the filename. */
  q?: string;
  cursor?: string;
  limit?: number;
}

export interface ContractCheck {
  server: string;
  client: string;
  fit: ContractFit;
}

export type Client = ReturnType<typeof createClient>;

/** Creates a client for the cms admin JSON API. */
export function createClient(options: ClientOptions = {}) {
  const base = trimTrailingSlashes(options.baseUrl ?? DEFAULT_BASE_URL);
  const doFetch = options.fetch ?? globalThis.fetch.bind(globalThis);

  async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
    const init: RequestInit = { method, credentials: "same-origin", headers: { Accept: "application/json" } };
    if (body instanceof FormData) {
      // fetch sets the multipart content type and its boundary.
      init.body = body;
    } else if (method !== "GET") {
      // The server refuses any write, bodiless POST and DELETE included,
      // without a JSON content type: a cross-site form can never send one.
      init.headers = { Accept: "application/json", "Content-Type": "application/json" };
      if (body !== undefined) init.body = JSON.stringify(body);
    }
    const res = await doFetch(base + path, init);
    if (!res.ok) {
      const err = new CmsApiError(res.status, await errorBody(res));
      if ((res.status === 401 || res.status === 403) && options.onUnauthorized) {
        options.onUnauthorized(err);
      }
      throw err;
    }
    if (res.status === 204) return undefined as T;
    return (await res.json()) as T;
  }

  const get = <T>(path: string) => call<T>("GET", path);
  const id = encodeURIComponent;

  return {
    schema: () => get<Schema>("/schema"),

    /** Reads the server's contract and compares it with this client's. */
    async checkContract(): Promise<ContractCheck> {
      const { contract } = await get<Schema>("/schema");
      return { server: contract, client: CLIENT_CONTRACT, fit: compareContract(contract) };
    },

    entries: {
      list: (query: EntryListQuery) => get<Page<EntrySummary>>("/entries" + search(query)),
      get: (entryId: string) => get<Entry>(`/entries/${id(entryId)}`),
      create: (input: EntryInput & { type: string }) => call<Entry>("POST", "/entries", input),
      update: (entryId: string, input: EntryInput) => call<Entry>("PUT", `/entries/${id(entryId)}`, input),
      remove: (entryId: string) => call<void>("DELETE", `/entries/${id(entryId)}`),
      /**
       * Publishes the entry. With a working copy, expected is the draft token
       * the editor holds (Draft.updated_at; omit it when there is no draft):
       * a draft saved elsewhere since rejects with a 409, code "stale".
       */
      publish: (entryId: string, expected?: string) =>
        call<Entry>("POST", `/entries/${id(entryId)}/publish`, tokenBody(expected)),
      /** Returns the entry to draft. A singleton's is refused with a 400 (contract 0.9). */
      unpublish: (entryId: string) => call<Entry>("POST", `/entries/${id(entryId)}/unpublish`),
    },

    /** The working copy. These routes exist only when the host wires drafts. */
    drafts: {
      /**
       * The saved draft, or null on a 404: the entry has no draft, or no
       * longer exists. Entry.has_draft says whether to ask.
       */
      async get(entryId: string): Promise<Draft | null> {
        try {
          return await get<Draft>(`/entries/${id(entryId)}/draft`);
        } catch (e) {
          if (e instanceof CmsApiError && e.status === 404) return null;
          throw e;
        }
      },
      /**
       * Saves the working copy while the stored draft still has the token
       * expected (Draft.updated_at; omit it when there is no draft yet). A
       * draft saved elsewhere since rejects with a 409, code "stale", whose
       * currentUpdatedAt is the stored token. Resolves to the draft as stored:
       * its updated_at is the next token.
       */
      save: (entryId: string, input: EntryInput, expected?: string) =>
        call<Draft>("PUT", `/entries/${id(entryId)}/draft`, expected ? { ...input, expected_updated_at: expected } : input),
      /** Deletes the working copy while it still has the token expected; stale as save. */
      discard: (entryId: string, expected?: string) =>
        call<void>("DELETE", `/entries/${id(entryId)}/draft`, tokenBody(expected)),
    },

    singletons: {
      /** The singleton's one entry; a 404 before it is first saved. */
      get: (type: string) => get<Entry>(`/singletons/${id(type)}`),
      /**
       * Creates the singleton (201), or without a working copy replaces it
       * live (200). With a working copy it is create-only (contract 0.9): once
       * the entry exists it rejects with a 409, code "already_exists" (a bad
       * body gets its 400 first), and edits go through drafts.save and
       * entries.publish. entries.update still edits a singleton live.
       */
      save: (type: string, input: EntryInput) => call<Entry>("PUT", `/singletons/${id(type)}`, input),
    },

    terms: {
      list: () => get<Items<Term>>("/terms"),
      get: (termId: string) => get<Term>(`/terms/${id(termId)}`),
      create: (input: TermInput) => call<Term>("POST", "/terms", input),
      update: (termId: string, input: TermInput) => call<Term>("PUT", `/terms/${id(termId)}`, input),
      remove: (termId: string) => call<void>("DELETE", `/terms/${id(termId)}`),
    },

    menus: {
      list: () => get<Items<Menu>>("/menus"),
      get: (menuId: string) => get<MenuDetail>(`/menus/${id(menuId)}`),
      create: (name: string) => call<Menu>("POST", "/menus", { name }),
      rename: (menuId: string, name: string) => call<Menu>("PUT", `/menus/${id(menuId)}`, { name }),
      remove: (menuId: string) => call<void>("DELETE", `/menus/${id(menuId)}`),
      addItem: (menuId: string, input: MenuItemInput) => call<MenuItem>("POST", `/menus/${id(menuId)}/items`, input),
      updateItem: (itemId: string, input: MenuItemInput) => call<MenuItem>("PUT", `/menu-items/${id(itemId)}`, input),
      removeItem: (itemId: string) => call<void>("DELETE", `/menu-items/${id(itemId)}`),
    },

    media: {
      /** A page of assets, newest first. */
      list: (query: MediaListQuery = {}) => get<Page<Asset>>("/media" + search(query)),
      get: (assetId: string) => get<Asset>(`/media/${id(assetId)}`),
      /** Uploads one file. The server sniffs its type and measures images. */
      upload(file: Blob, filename?: string): Promise<Asset> {
        const form = new FormData();
        form.append("file", file, filename ?? (file instanceof File ? file.name : "upload"));
        return call<Asset>("POST", "/media", form);
      },
      updateAlt: (assetId: string, alt: string) => call<Asset>("PUT", `/media/${id(assetId)}`, { alt }),
      remove: (assetId: string) => call<void>("DELETE", `/media/${id(assetId)}`),
    },

    inquiries: {
      list: () => get<Items<Inquiry>>("/inquiries"),
    },
  };
}

/** The body of a conditional publish or discard: none without a token. */
function tokenBody(expected: string | undefined): { expected_updated_at: string } | undefined {
  return expected ? { expected_updated_at: expected } : undefined;
}

function search(params: object): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== "") q.set(k, String(v));
  }
  const s = q.toString();
  return s === "" ? "" : "?" + s;
}

async function errorBody(res: Response): Promise<ErrorBody> {
  const text = await res.text();
  try {
    const parsed: unknown = JSON.parse(text);
    if (parsed !== null && typeof parsed === "object" && typeof (parsed as ErrorBody).message === "string") {
      return parsed as ErrorBody;
    }
  } catch {
    // Not JSON: a proxy or the gate answered. Fall through.
  }
  return { message: text.trim() || res.statusText || `HTTP ${res.status}` };
}

/** s without its trailing slashes; a loop, not a regex, so it stays linear. */
function trimTrailingSlashes(s: string): string {
  let end = s.length;
  while (end > 0 && s.charCodeAt(end - 1) === 47) end--;
  return s.slice(0, end);
}

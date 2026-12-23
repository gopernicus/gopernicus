// The admin JSON API's wire shapes, field for field from the Go adapter
// (pockets/cms/internal/inbound/adminapi). Names stay snake_case so these
// types are the contract itself. Times are RFC 3339 strings.

/** A JSON value whose shape the field's kind decides. */
export type JsonValue =
  | string
  | number
  | boolean
  | null
  | JsonValue[]
  | { [key: string]: JsonValue };

export type EntryStatus = "draft" | "published";

/**
 * An entry list's status filter: an entry status, or "pending" for the
 * entries with a saved working copy, newest draft first (needs
 * capabilities.working_copy; it takes no q or order).
 */
export type EntryListStatus = EntryStatus | "pending";

export interface Option {
  value: string;
  label: string;
}

export interface Field {
  key: string;
  label: string;
  kind: string;
  required: boolean;
  rel_to?: string;
  help?: string;
  fields?: Field[];
  blocks?: string[];
  options?: Option[];
}

/** One entry-list ordering: value is the entries list's order parameter. */
export interface Order {
  value: string;
  label: string;
}

export interface ContentType {
  slug: string;
  singular: string;
  plural: string;
  hierarchical: boolean;
  routable: boolean;
  singleton: boolean;
  templates: string[];
  fields: Field[];
  /** The entry-list orderings, the server's default first. */
  orders: Order[];
}

export interface BlockDef {
  type: string;
  label: string;
  help?: string;
  fields: Field[];
}

export interface Kind {
  name: string;
  /** True when a plugin, not the cms core, registered the kind. */
  plugin: boolean;
}

/** The optional server features the host wired. */
export interface Capabilities {
  /** Drafts, autosave and revisions (the entry draft routes are mounted). */
  working_copy: boolean;
  /** The theme-rendered preview route is mounted. */
  preview: boolean;
  /**
   * Set with preview: where it is mounted ({preview_path}/{id}), relative to
   * the cms mount like `url`.
   */
  preview_path?: string;
  /** The media upload policy (contract 0.8). */
  upload: UploadPolicy;
}

/** What the server accepts as one media upload. */
export interface UploadPolicy {
  /**
   * The request body cap, after the server's 32 MiB default. The multipart
   * framing counts against it, so a file of exactly this size is still refused.
   */
  max_bytes: number;
  /** The media types allowed. Advisory: the server sniffs the bytes and decides. */
  allowed_types: string[];
}

/** GET schema: the registry the admin renders forms from. */
export interface Schema {
  contract: string;
  capabilities: Capabilities;
  types: ContentType[];
  blocks: BlockDef[];
  kinds: Kind[];
}

export interface Entry {
  id: string;
  type: string;
  slug: string;
  title: string;
  status: EntryStatus;
  excerpt: string;
  author: string;
  template: string;
  parent_id: string;
  menu_order: number;
  /** A richtext document, or null when the entry has no body. */
  body: JsonValue;
  fields: Record<string, JsonValue>;
  term_ids: string[];
  published_at: string | null;
  created_at: string;
  updated_at: string;
  /** True when a saved working copy differs from the live entry. */
  has_draft: boolean;
  /**
   * The public path at the live slug; served only while published. A pending
   * draft's slug does not move it. Absent when the type has no route or the
   * host mounts no public routes. It is relative to the cms mount: a host
   * that mounts the pocket under a `pockets.PrefixRegistrar` prefix gets
   * paths without that prefix.
   */
  url?: string;
}

/** One row of an entry list. */
export interface EntrySummary {
  id: string;
  type: string;
  slug: string;
  title: string;
  status: EntryStatus;
  published_at: string | null;
  updated_at: string;
  /** As on Entry. */
  url?: string;
  /** True when the entry has a saved working copy. Absent without capabilities.working_copy. */
  has_draft?: boolean;
  /** The working copy's title, set only with has_draft. title stays the live title. */
  draft_title?: string;
  /** When the working copy was last saved, set only with has_draft. */
  draft_updated_at?: string;
}

/** The body of POST entries, PUT entries/{id}, PUT singletons and PUT drafts. */
export interface EntryInput {
  type?: string;
  title: string;
  /**
   * The URL slug, unique across every content type. Omitted or empty derives
   * it from the title on create, moving to the first free `-2`, `-3`, …
   * suffix, and keeps the current slug on update, so a title edit never moves
   * a URL. A slug given here that is taken or reserved is refused on `slug`
   * with code `already_in_use` or `reserved`, never suffixed.
   */
  slug?: string;
  excerpt?: string;
  body?: JsonValue;
  author?: string;
  status?: EntryStatus;
  template?: string;
  parent_id?: string;
  menu_order?: number;
  fields?: Record<string, JsonValue>;
  term_ids?: string[];
}

/** An entry's saved working copy. */
export interface Draft {
  entry_id: string;
  title: string;
  /** The slug publishing the draft gives the entry. */
  slug: string;
  excerpt: string;
  author: string;
  template: string;
  parent_id: string;
  menu_order: number;
  body: JsonValue;
  fields: Record<string, JsonValue>;
  term_ids: string[];
  updated_at: string;
}

/** A cursor-paged list. */
export interface Page<T> {
  items: T[];
  next_cursor?: string;
  has_more?: boolean;
  has_prev?: boolean;
  previous_cursor?: string;
  total?: number;
}

/** An unpaged collection, shaped like a page. */
export interface Items<T> {
  items: T[];
}

/** A tag: the only term kind. */
export interface Term {
  id: string;
  /** Always "tag". */
  kind: string;
  slug: string;
  name: string;
  created_at: string;
  updated_at: string;
}

export interface TermInput {
  name: string;
  /** Omitted or empty derives it from the name on create and keeps the current slug on update. */
  slug?: string;
}

export interface Menu {
  id: string;
  name: string;
  slug: string;
  created_at: string;
  updated_at: string;
}

export interface MenuItem {
  id: string;
  menu_id: string;
  label: string;
  url: string;
  parent_id: string;
  position: number;
  created_at: string;
  updated_at: string;
}

export interface MenuDetail extends Menu {
  items: MenuItem[];
}

export interface MenuItemInput {
  label: string;
  url: string;
  parent_id?: string;
  position?: number;
}

export interface Asset {
  id: string;
  filename: string;
  content_type: string;
  size: number;
  alt: string;
  /** Pixel width; 0 when the asset is not an image the server could measure. */
  width: number;
  height: number;
  url: string;
  created_at: string;
}

export interface Inquiry {
  id: string;
  name: string;
  email: string;
  message: string;
  created_at: string;
}

export interface FieldError {
  field: string;
  message: string;
  /** A stable code, e.g. `required`, `invalid_format`, or on `slug` `already_in_use` and `reserved`. */
  code?: string;
}

/** The body of every non-2xx JSON response. */
export interface ErrorBody {
  message: string;
  code?: string;
  fields?: FieldError[];
  current_updated_at?: string;
}

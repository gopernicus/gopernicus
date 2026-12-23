// One content type's entries: title search, status filter, the orders the
// schema offers, and cursor paging with "Load more". The filters live in the
// URL query, so Back from an entry restores the list the editor left. A
// published entry with a public URL links to its live page. With a working
// copy, a row with a saved draft is marked, and the "Pending changes" status
// lists only those, newest draft first, without search or order.

import { useEffect, useId, useRef, useState } from "react";
import type { EntryListQuery, EntryListStatus, EntrySummary } from "@gopernicus/cms-client";
import { formMessage, useKit } from "@gopernicus/cms-admin-kit";
import { editableType, ScreenTitle, SessionEnded, useAdmin } from "../context.tsx";
import { statusOf } from "../boot.ts";
import { useRouter } from "../router.tsx";
import { appendUnseen } from "../paging.ts";
import { listFilters, listSearch, routePath, type ListFilters } from "../routes.ts";
import { formatDateTime, statusLabel } from "./format.ts";

const PAGE_SIZE = 20;
const SEARCH_DELAY_MS = 300;

interface ListState {
  items: EntrySummary[];
  cursor: string | undefined;
  loading: boolean;
  error: string;
  /** A 401: the session ended; the screen says so in place. */
  signedOut?: boolean;
}

export function EntryList({ type }: { type: string }) {
  const { client, schema, notice, setNotice } = useAdmin();
  const { announce } = useKit();
  const { href, search, setSearch } = useRouter();
  const ct = editableType(schema, type)!;
  const plural = ct.plural || ct.slug;
  const orderValues = ct.orders.map((o) => o.value);
  const workingCopy = schema.capabilities.working_copy;
  const filters = listFilters(search, orderValues);
  // Without a working copy there is nothing pending: the filter reads as any.
  const status = filters.status === "pending" && !workingCopy ? "" : filters.status;
  const pending = status === "pending";
  const { q: query, order } = filters;
  // The server takes no search or order with "pending".
  const listQuery = (cursor?: string): EntryListQuery => ({
    type,
    ...(pending ? { status } : { q: query, ...(status ? { status } : {}), order }),
    limit: PAGE_SIZE,
    ...(cursor ? { cursor } : {}),
  });
  const [q, setQ] = useState(query);
  const [list, setList] = useState<ListState>({ items: [], cursor: undefined, loading: true, error: "" });
  const filtered = useRef(false);
  // Bumped by every fresh load, so a "Load more" answer for older filters is dropped.
  const generation = useRef(0);
  const ids = { q: useId(), qHint: useId(), status: useId(), order: useId() };
  // The notice the previous screen left ("Deleted …") shows once, also when
  // it arrives after this screen (a final save that failed on the way out).
  const [shownNotice, setShownNotice] = useState(notice);
  useEffect(() => {
    if (!notice) return;
    setShownNotice(notice);
    setNotice(null);
  }, [notice, setNotice]);

  // From the live URL, not this render's filters: the search delay can end after another change.
  const setFilters = (next: Partial<ListFilters>) =>
    setSearch(listSearch({ ...listFilters(window.location.search, orderValues), ...next }, orderValues));

  // Search waits for a pause in typing.
  useEffect(() => {
    const t = setTimeout(() => setFilters({ q: q.trim() }), SEARCH_DELAY_MS);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [q]);

  // The URL changed under the box (Back, or a link to the bare list): follow it.
  useEffect(() => {
    setQ((cur) => (cur.trim() === query ? cur : query));
  }, [query]);

  useEffect(() => {
    let live = true;
    generation.current++;
    setList((l) => ({ ...l, loading: true, error: "" }));
    client.entries.list(listQuery()).then(
      (page) => {
        if (!live) return;
        setList({ items: page.items, cursor: page.has_more ? page.next_cursor : undefined, loading: false, error: "" });
        // Announce results only after the editor changed the filters.
        if (filtered.current) announce(`${page.items.length}${page.has_more ? "+" : ""} ${page.items.length === 1 ? (ct.singular || ct.slug).toLowerCase() : plural.toLowerCase()} shown.`);
      },
      (err: unknown) => live && setList((l) => ({ ...l, loading: false, error: formMessage(err), signedOut: statusOf(err) === 401 })),
    );
    return () => { live = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [client, type, query, status, order, announce, ct, plural]);

  async function loadMore() {
    if (!list.cursor || list.loading) return;
    const gen = generation.current;
    setList((l) => ({ ...l, loading: true, error: "" }));
    try {
      const page = await client.entries.list(listQuery(list.cursor));
      if (gen !== generation.current) return;
      // One merge, of the rows this call started from: a fresh load would have
      // bumped the generation, and the busy guard admits one load more at a time.
      const items = appendUnseen(list.items, page.items);
      setList({ items, cursor: page.has_more ? page.next_cursor : undefined, loading: false, error: "" });
      announce(`${items.length - list.items.length} more loaded.`);
    } catch (err) {
      if (gen === generation.current) setList((l) => ({ ...l, loading: false, error: formMessage(err), signedOut: statusOf(err) === 401 }));
    }
  }

  const changed = <T,>(set: (v: T) => void) => (v: T) => { filtered.current = true; set(v); };

  return (
    <>
      <div className="gp-admin__heading">
        <ScreenTitle>{plural}</ScreenTitle>
        <a className="gp-button gp-button--primary" href={href(routePath({ name: "new", type }))}>
          New {(ct.singular || ct.slug).toLowerCase()}
        </a>
      </div>
      {shownNotice && <p className="gp-admin__notice">{shownNotice}</p>}
      <search className="gp-admin__filters">
        <form onSubmit={(e) => { e.preventDefault(); filtered.current = true; setFilters({ q: q.trim() }); }}>
          {!pending && (
            <div className="gp-field">
              <label htmlFor={ids.q}>Search titles</label>
              {workingCopy && <p id={ids.qHint} className="gp-help">Matches the live title, not pending changes.</p>}
              <input id={ids.q} type="search" className="gp-input" value={q} autoComplete="off" spellCheck={false}
                aria-describedby={workingCopy ? ids.qHint : undefined}
                onChange={(e) => changed(setQ)(e.target.value)} />
            </div>
          )}
          <div className="gp-field">
            <label htmlFor={ids.status}>Status</label>
            <select id={ids.status} className="gp-select" value={status} onChange={(e) => changed(setFilters)({ status: e.target.value as "" | EntryListStatus })}>
              <option value="">Any</option>
              <option value="draft">Draft</option>
              <option value="published">Published</option>
              {workingCopy && <option value="pending">Pending changes</option>}
            </select>
          </div>
          {!pending && (
            <div className="gp-field">
              <label htmlFor={ids.order}>Order</label>
              <select id={ids.order} className="gp-select" value={order} onChange={(e) => changed(setFilters)({ order: e.target.value })}>
                {ct.orders.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
              </select>
            </div>
          )}
        </form>
      </search>
      {list.error && <p className="gp-error" role="alert">{list.signedOut ? <SessionEnded /> : list.error}</p>}
      {list.items.length > 0 && (
        <table className="gp-admin__table">
          <caption className="gp-visually-hidden">{plural}</caption>
          <thead>
            <tr><th scope="col">Title</th><th scope="col">Status</th><th scope="col">Updated</th><th scope="col"><span className="gp-visually-hidden">On the site</span></th></tr>
          </thead>
          <tbody>
            {list.items.map((it) => (
              <tr key={it.id}>
                <th scope="row"><a href={href(routePath({ name: "edit", type, id: it.id }))}>{rowTitle(it)}</a></th>
                <td>
                  <span className={`gp-admin__status gp-admin__status--${it.status}`}>{statusLabel(it.status)}</span>
                  {it.has_draft && <><span className="gp-visually-hidden">, </span> <span className="gp-admin__status gp-admin__status--pending">Pending changes</span></>}
                </td>
                <td>
                  {it.has_draft && it.draft_updated_at
                    ? <><span className="gp-visually-hidden">Draft saved </span><time dateTime={it.draft_updated_at}>{formatDateTime(it.draft_updated_at)}</time></>
                    : <time dateTime={it.updated_at}>{formatDateTime(it.updated_at)}</time>}
                </td>
                <td>
                  {it.status === "published" && it.url && (
                    <a href={it.url} target="_blank" rel="noopener">
                      View on site<span className="gp-visually-hidden"> for {it.title || it.slug} (opens in a new tab)</span>
                    </a>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {!list.loading && !list.error && list.items.length === 0 && (
        <p>{pending ? `No ${plural.toLowerCase()} have pending changes.` : query || status ? `No ${plural.toLowerCase()} match.` : `No ${plural.toLowerCase()} yet.`}</p>
      )}
      {list.loading && list.items.length === 0 && <p>Loading…</p>}
      {list.cursor && (
        // Never disabled while loading: a disabled button drops keyboard focus.
        <button type="button" className="gp-button" aria-busy={list.loading} onClick={() => void loadMore()}>
          {list.loading ? "Loading…" : "Load more"}
        </button>
      )}
    </>
  );
}

/** A never-published entry lists under its working title; otherwise the live title. */
function rowTitle(it: EntrySummary): string {
  const working = it.has_draft && it.published_at === null ? it.draft_title : undefined;
  return working || it.title || it.slug || "(untitled)";
}

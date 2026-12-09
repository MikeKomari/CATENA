"use client";

import { useParams } from "next/navigation";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Dialog } from "@/components/Dialog";
import { EnvHeader } from "@/components/EnvHeader";
import { VerifyChain } from "@/components/VerifyChain";
import { api, errorText } from "@/lib/api";
import { formatTime, shortHash } from "@/lib/format";
import type { AuditEvent, Page } from "@/lib/types";

type Filters = { actor_id: string; action: string; target_type: string; target_id: string; outcome: string; from: string; to: string };
const EMPTY: Filters = { actor_id: "", action: "", target_type: "", target_id: "", outcome: "", from: "", to: "" };
const PAGE_SIZE = 50;

/** The filters alone, for the CSV export (which takes the same filters). */
function filterQuery(f: Filters): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(f)) {
    if (!v) continue;
    q.set(k, k === "from" || k === "to" ? new Date(v).toISOString() : v.trim());
  }
  return q.toString();
}

function toQuery(f: Filters, cursor?: string): string {
  const q = new URLSearchParams({ limit: String(PAGE_SIZE) });
  for (const [k, v] of Object.entries(f)) {
    if (!v) continue;
    q.set(k, k === "from" || k === "to" ? new Date(v).toISOString() : v.trim());
  }
  if (cursor) q.set("cursor", cursor);
  return q.toString();
}

export default function EventsPage() {
  const { appId, envId } = useParams<{ appId: string; envId: string }>();
  const [draft, setDraft] = useState<Filters>(EMPTY);
  const [filters, setFilters] = useState<Filters>(EMPTY);
  // The first page is keyed by filters + refresh count; "Load more" appends.
  const [refresh, setRefresh] = useState(0);
  const key = `${envId}|${toQuery(filters)}|${refresh}`;
  const [state, setState] = useState<{ key: string; events: AuditEvent[]; cursor: string | null; error: string | null }>({
    key: "", events: [], cursor: null, error: null,
  });
  const [moreLoading, setMoreLoading] = useState(false);
  const [selected, setSelected] = useState<AuditEvent | null>(null);
  const loading = state.key !== key || moreLoading;
  const { events, cursor, error } = state;

  useEffect(() => {
    let cancelled = false;
    api<Page<AuditEvent>>(`/v1/environments/${envId}/events?${toQuery(filters)}`).then(
      (page) => !cancelled && setState({ key, events: page.data, cursor: page.next_cursor, error: null }),
      (e: unknown) => !cancelled && setState({ key, events: [], cursor: null, error: errorText(e) }),
    );
    return () => {
      cancelled = true;
    };
  }, [envId, filters, key]);

  const loadMore = useCallback(async () => {
    if (!cursor) return;
    setMoreLoading(true);
    try {
      const page = await api<Page<AuditEvent>>(`/v1/environments/${envId}/events?${toQuery(filters, cursor)}`);
      setState((s) => ({ ...s, events: [...s.events, ...page.data], cursor: page.next_cursor }));
    } catch (e) {
      setState((s) => ({ ...s, error: errorText(e) }));
    } finally {
      setMoreLoading(false);
    }
  }, [cursor, envId, filters]);

  const apply = (e: FormEvent) => {
    e.preventDefault();
    setFilters(draft);
  };
  const set = (k: keyof Filters) => (e: { target: { value: string } }) => setDraft({ ...draft, [k]: e.target.value });

  return (
    <>
      <EnvHeader appId={appId} envId={envId} current="events" />
      <div className="spread" style={{ marginBottom: 12 }}>
        <VerifyChain envId={envId} />
        <div className="row">
          <a className="button" href={`/v1/environments/${envId}/events/export?format=csv${filterQuery(filters) ? `&${filterQuery(filters)}` : ""}`}
            download title="The events matching the applied filters, as a spreadsheet">
            Export CSV
          </a>
          <a className="button" href={`/v1/environments/${envId}/events/export?format=ndjson`} download
            title="Every event with its hashes, for checking offline with catena-verify (filters do not apply)">
            Export all (NDJSON)
          </a>
          <button type="button" onClick={() => setRefresh((n) => n + 1)}>Refresh</button>
        </div>
      </div>

      <form className="filters card" onSubmit={apply} aria-label="Filter events">
        <div className="field"><label htmlFor="f-actor">Actor ID</label><input id="f-actor" type="search" value={draft.actor_id} onChange={set("actor_id")} /></div>
        <div className="field"><label htmlFor="f-action">Action</label><input id="f-action" type="search" placeholder="user.login" value={draft.action} onChange={set("action")} /></div>
        <div className="field"><label htmlFor="f-ttype">Target type</label><input id="f-ttype" type="search" value={draft.target_type} onChange={set("target_type")} /></div>
        <div className="field"><label htmlFor="f-tid">Target ID</label><input id="f-tid" type="search" value={draft.target_id} onChange={set("target_id")} /></div>
        <div className="field">
          <label htmlFor="f-outcome">Outcome</label>
          <select id="f-outcome" value={draft.outcome} onChange={set("outcome")}>
            <option value="">Any</option><option value="success">success</option><option value="failure">failure</option>
          </select>
        </div>
        <div className="field"><label htmlFor="f-from">From</label><input id="f-from" type="datetime-local" value={draft.from} onChange={set("from")} /></div>
        <div className="field"><label htmlFor="f-to">To</label><input id="f-to" type="datetime-local" value={draft.to} onChange={set("to")} /></div>
        <div className="row">
          <button type="submit" className="primary">Apply</button>
          <button type="button" onClick={() => { setDraft(EMPTY); setFilters(EMPTY); }}>Clear</button>
        </div>
      </form>

      {error && <p className="error" role="alert">{error}</p>}
      <div className="table-wrap">
        <table>
          <caption className="skip">Events, newest first. Select a row for details.</caption>
          <thead>
            <tr>
              <th scope="col">Seq</th><th scope="col">Occurred</th><th scope="col">Actor</th>
              <th scope="col">Action</th><th scope="col">Target</th><th scope="col">Outcome</th>
            </tr>
          </thead>
          <tbody>
            {events.map((e) => (
              <tr key={e.seq} className="clickable" tabIndex={0} onClick={() => setSelected(e)}
                onKeyDown={(k) => { if (k.key === "Enter" || k.key === " ") { k.preventDefault(); setSelected(e); } }}>
                <td className="mono">{e.seq}</td>
                <td title={e.occurred_at}>{formatTime(e.occurred_at)}</td>
                <td>{e.actor.display ?? e.actor.id} <span className="hint">({e.actor.type})</span></td>
                <td className="mono">{e.action}</td>
                <td>{e.target.type}: {e.target.display ?? e.target.id}</td>
                <td><span className={`badge ${e.outcome === "success" ? "ok" : "bad"}`}>{e.outcome}</span></td>
              </tr>
            ))}
            {!loading && events.length === 0 && (
              <tr><td colSpan={6} className="empty">No events match. Send one from your app or use Setup → Send test event.</td></tr>
            )}
          </tbody>
        </table>
      </div>
      <div className="row" style={{ marginTop: 12 }}>
        {cursor && <button type="button" onClick={loadMore} disabled={loading}>Load more</button>}
        {loading && <span className="hint">Loading…</span>}
      </div>

      <Dialog open={selected !== null} onClose={() => setSelected(null)} title={selected ? `Event #${selected.seq}` : "Event"} className="drawer">
        {selected && (
          <div className="stack">
            <dl className="kv">
              <dt>Seq</dt><dd className="mono">{selected.seq}</dd>
              <dt>Event ID</dt><dd className="mono">{selected.event_id}</dd>
              <dt>Action</dt><dd className="mono">{selected.action}</dd>
              <dt>Outcome</dt><dd>{selected.outcome}</dd>
              <dt>Occurred at</dt><dd className="mono">{selected.occurred_at}</dd>
              <dt>Received at</dt><dd className="mono">{selected.received_at}</dd>
              <dt>Hash</dt><dd className="mono" title={selected.hash}>{shortHash(selected.hash)}</dd>
              <dt>Previous hash</dt><dd className="mono" title={selected.prev_hash}>{shortHash(selected.prev_hash)}</dd>
            </dl>
            <div>
              <label>Full record</label>
              <pre className="code"><code>{JSON.stringify(selected, null, 2)}</code></pre>
            </div>
          </div>
        )}
      </Dialog>
    </>
  );
}

"use client";

import Link from "next/link";
import { useApiGet } from "@/components/useLoad";
import { formatTime } from "@/lib/format";
import type { App, Page } from "@/lib/types";

export default function AppsPage() {
  const { data: res, error, loading } = useApiGet<[Page<App>]>("/v1/apps?limit=200");
  const data = res?.[0];
  const apps = (data?.data ?? []).filter((a) => !a.is_system);
  const system = data?.data.find((a) => a.is_system);
  return (
    <>
      <div className="spread">
        <div>
          <h1>Apps</h1>
          <p className="sub">Each app has environments; each environment has its own keys and its own hash chain.</p>
        </div>
        <Link className="button primary" href="/apps/new">Add app</Link>
      </div>
      {error && <p className="error">{error}</p>}
      {loading && !data && <p className="hint">Loading…</p>}
      {data && apps.length === 0 && (
        <div className="card empty">
          <p>No apps yet. Add one to get an API key and send your first event in a few minutes.</p>
          <Link className="button primary" href="/apps/new">Add your first app</Link>
        </div>
      )}
      {apps.length > 0 && (
        <div className="table-wrap">
          <table>
            <thead>
              <tr><th scope="col">Name</th><th scope="col">Slug</th><th scope="col">Created</th></tr>
            </thead>
            <tbody>
              {apps.map((a) => (
                <tr key={a.id}>
                  <td><Link href={`/apps/${a.id}`}>{a.name}</Link></td>
                  <td className="mono">{a.slug}</td>
                  <td>{formatTime(a.created_at)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {system && (
        <p className="hint" style={{ marginTop: 20 }}>
          Your workspace&apos;s own activity (sign-ins, app and key changes) is recorded in{" "}
          <Link href={`/apps/${system.id}`}>{system.name}</Link>.
        </p>
      )}
    </>
  );
}

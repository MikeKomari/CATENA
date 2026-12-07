"use client";

import Link from "next/link";
import { useParams } from "next/navigation";
import { useState, type FormEvent } from "react";
import { useApiGet } from "@/components/useLoad";
import { api, errorText } from "@/lib/api";
import { formatTime } from "@/lib/format";
import type { App, Environment, EnvironmentKind, Page } from "@/lib/types";

export default function AppPage() {
  const { appId } = useParams<{ appId: string }>();
  const { data, error, reload } = useApiGet<[App, Page<Environment>]>(`/v1/apps/${appId}`, `/v1/apps/${appId}/environments?limit=200`);
  const [name, setName] = useState("");
  const [kind, setKind] = useState<EnvironmentKind>("test");
  const [formError, setFormError] = useState<string | null>(null);
  const app = data?.[0];
  const envs = data?.[1].data ?? [];

  const addEnv = async (e: FormEvent) => {
    e.preventDefault();
    setFormError(null);
    try {
      await api<Environment>(`/v1/apps/${appId}/environments`, { method: "POST", body: { name, kind } });
      setName("");
      reload();
    } catch (err) {
      setFormError(errorText(err));
    }
  };

  if (error) return <p className="error">{error}</p>;
  return (
    <>
      <div className="crumbs"><Link href="/apps">Apps</Link> / {app?.name ?? "…"}</div>
      <h1>{app?.name ?? "…"}</h1>
      <p className="sub mono">{app?.slug}</p>
      {app?.is_system && (
        <div className="notice" style={{ marginBottom: 16 }}>
          This built-in app records your workspace&apos;s own activity. It accepts no API keys.
        </div>
      )}
      <h2>Environments</h2>
      <div className="table-wrap">
        <table>
          <thead><tr><th scope="col">Name</th><th scope="col">Kind</th><th scope="col">Created</th><th scope="col"><span className="skip">Links</span></th></tr></thead>
          <tbody>
            {envs.map((e) => (
              <tr key={e.id}>
                <td><Link href={`/apps/${appId}/env/${e.id}/events`}>{e.name}</Link></td>
                <td><span className={`badge${e.kind === "live" ? " live" : ""}`}>{e.kind}</span></td>
                <td>{formatTime(e.created_at)}</td>
                <td className="row">
                  <Link href={`/apps/${appId}/env/${e.id}/events`}>Events</Link>
                  {!app?.is_system && <Link href={`/apps/${appId}/env/${e.id}/keys`}>Keys</Link>}
                  {!app?.is_system && <Link href={`/apps/${appId}/env/${e.id}/setup`}>Setup</Link>}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {app && !app.is_system && (
        <form className="card" onSubmit={addEnv} style={{ marginTop: 20, maxWidth: 560 }}>
          <h2 style={{ marginTop: 0 }}>Add environment</h2>
          <div className="row">
            <div className="field">
              <label htmlFor="new-env">Name</label>
              <input id="new-env" type="text" required pattern="[a-z0-9]([a-z0-9\-]{0,30}[a-z0-9])?" value={name}
                onChange={(e) => setName(e.target.value)} placeholder="staging" />
            </div>
            <div className="field">
              <label htmlFor="new-kind">Kind</label>
              <select id="new-kind" value={kind} onChange={(e) => setKind(e.target.value as EnvironmentKind)}>
                <option value="test">test</option>
                <option value="live">live</option>
              </select>
            </div>
          </div>
          {formError && <p className="error" role="alert">{formError}</p>}
          <button type="submit" className="primary" disabled={!name}>Add environment</button>
          <p className="hint">Then create a key for it on its Keys page.</p>
        </form>
      )}
    </>
  );
}

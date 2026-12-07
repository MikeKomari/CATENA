"use client";

import { useParams } from "next/navigation";
import { useState } from "react";
import { Dialog } from "@/components/Dialog";
import { EnvHeader } from "@/components/EnvHeader";
import { KeyReveal } from "@/components/KeyReveal";
import { useApiGet } from "@/components/useLoad";
import { api, errorText } from "@/lib/api";
import { formatTime, relativeTime } from "@/lib/format";
import type { ApiKey, ApiKeyCreated, Page } from "@/lib/types";

const MAX_ACTIVE = 2;

export default function KeysPage() {
  const { appId, envId } = useParams<{ appId: string; envId: string }>();
  const { data: res, error, reload } = useApiGet<[Page<ApiKey>]>(`/v1/environments/${envId}/keys?limit=200`);
  const data = res?.[0];
  const [created, setCreated] = useState<ApiKeyCreated | null>(null);
  const [revoking, setRevoking] = useState<ApiKey | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const keys = data?.data ?? [];
  const active = keys.filter((k) => !k.revoked_at).length;

  const create = async () => {
    setActionError(null);
    try {
      setCreated(await api<ApiKeyCreated>(`/v1/environments/${envId}/keys`, { method: "POST" }));
      reload();
    } catch (e) {
      setActionError(errorText(e));
    }
  };

  const revoke = async () => {
    if (!revoking) return;
    setActionError(null);
    try {
      await api<ApiKey>(`/v1/keys/${revoking.id}/revoke`, { method: "POST" });
      setRevoking(null);
      reload();
    } catch (e) {
      setActionError(errorText(e));
    }
  };

  return (
    <>
      <EnvHeader appId={appId} envId={envId} current="keys" />
      <div className="spread" style={{ marginBottom: 12 }}>
        <p className="hint" style={{ margin: 0, maxWidth: 620 }}>
          Keys can only send events. Up to {MAX_ACTIVE} can be active, so you can rotate without downtime: create a new
          key, deploy it, then revoke the old one.
        </p>
        <button type="button" className="primary" onClick={create} disabled={active >= MAX_ACTIVE}>
          Create key
        </button>
      </div>
      {active >= MAX_ACTIVE && <p className="hint">Revoke a key to create another.</p>}
      {(error || actionError) && <p className="error" role="alert">{error || actionError}</p>}
      <div className="table-wrap">
        <table>
          <thead>
            <tr><th scope="col">Key</th><th scope="col">Status</th><th scope="col">Created</th><th scope="col">Last used</th><th scope="col"><span className="skip">Actions</span></th></tr>
          </thead>
          <tbody>
            {keys.map((k) => (
              <tr key={k.id}>
                <td className="mono">{k.prefix}…{k.last4}</td>
                <td>{k.revoked_at ? <span className="badge bad">revoked {relativeTime(k.revoked_at)}</span> : <span className="badge ok">active</span>}</td>
                <td>{formatTime(k.created_at)}</td>
                <td title={k.last_used_at ?? undefined}>{relativeTime(k.last_used_at)}</td>
                <td>{!k.revoked_at && <button type="button" className="danger" onClick={() => setRevoking(k)}>Revoke</button>}</td>
              </tr>
            ))}
            {data && keys.length === 0 && <tr><td colSpan={5} className="empty">No keys yet.</td></tr>}
          </tbody>
        </table>
      </div>

      <Dialog open={created !== null} onClose={() => setCreated(null)} title="New API key">
        {created && <KeyReveal apiKey={created.key} envVar={created.env_var} onDone={() => setCreated(null)} />}
      </Dialog>

      <Dialog open={revoking !== null} onClose={() => setRevoking(null)} title="Revoke key?">
        {revoking && (
          <div className="stack">
            <p>
              <span className="mono">{revoking.prefix}…{revoking.last4}</span> will stop working immediately. Apps still
              using it will get <code>401</code> errors. This cannot be undone.
            </p>
            <div className="row">
              <button type="button" className="danger" onClick={revoke}>Revoke key</button>
              <button type="button" onClick={() => setRevoking(null)}>Cancel</button>
            </div>
          </div>
        )}
      </Dialog>
    </>
  );
}

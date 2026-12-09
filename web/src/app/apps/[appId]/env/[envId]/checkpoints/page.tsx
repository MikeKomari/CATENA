"use client";

import { useParams } from "next/navigation";
import { useState } from "react";
import { CopyButton } from "@/components/CopyButton";
import { EnvHeader } from "@/components/EnvHeader";
import { useApiGet } from "@/components/useLoad";
import { ApiError, api, errorText } from "@/lib/api";
import { formatTime, shortHash } from "@/lib/format";
import type { Checkpoint, CheckpointKey, Page } from "@/lib/types";

/** Saves JSON as a file in the browser; nothing leaves the page. */
function download(name: string, value: unknown) {
  const url = URL.createObjectURL(new Blob([JSON.stringify(value, null, 2) + "\n"], { type: "application/json" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}

export default function CheckpointsPage() {
  const { appId, envId } = useParams<{ appId: string; envId: string }>();
  const { data, error, reload } = useApiGet<[Page<Checkpoint>]>(`/v1/environments/${envId}/checkpoints?limit=200`);
  const keyRes = useApiGet<[CheckpointKey]>(`/v1/checkpoint-key`);
  const key = keyRes.data?.[0];
  const off = /not configured/i.test(keyRes.error ?? "");
  const checkpoints = data?.[0].data ?? [];
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);

  const create = async () => {
    setBusy(true);
    setMessage(null);
    try {
      const cp = await api<Checkpoint>(`/v1/environments/${envId}/checkpoints`, { method: "POST" });
      setMessage({ ok: true, text: `Signed checkpoint at seq ${cp.seq}.` });
      reload();
    } catch (e) {
      const broken = e instanceof ApiError && e.status === 409 && /verification failed/i.test(e.problem?.title ?? "");
      setMessage({ ok: false, text: broken ? `Not signed: ${errorText(e)}` : errorText(e) });
    } finally {
      setBusy(false);
    }
  };

  const fileBase = `catena-checkpoints-${envId.slice(0, 8)}`;

  return (
    <>
      <EnvHeader appId={appId} envId={envId} current="checkpoints" />

      <section className="card stack" aria-labelledby="cp-why">
        <h2 id="cp-why" style={{ margin: 0 }}>Proof that survives a compromised server</h2>
        <p style={{ margin: 0 }}>
          A checkpoint is a signed note saying “this chain had <em>N</em> events ending in hash <em>H</em>”. Someone with full
          control of the server could rewrite events and recompute every hash, and <strong>Verify chain</strong> would still say
          OK. A checkpoint you saved <strong>somewhere else</strong> still catches it. Catena signs one every hour when there are
          new events; download them now and then and keep them off this server.
        </p>
      </section>

      {off ? (
        <p className="error" role="alert" style={{ marginTop: 16 }}>
          Checkpoints are off on this server. Set <code>CHECKPOINT_SIGNING_KEY</code> (see the runbook) and restart the API.
        </p>
      ) : (
        <>
          <section className="card stack" style={{ marginTop: 16 }} aria-labelledby="cp-key">
            <h2 id="cp-key" style={{ margin: 0 }}>Public key</h2>
            <p className="hint" style={{ margin: 0 }}>Save this once, outside this server. The offline checker needs it to trust a checkpoint.</p>
            {key ? (
              <div className="row">
                <code className="mono" style={{ wordBreak: "break-all" }}>{key.public_key}</code>
                <CopyButton text={key.public_key} />
                <span className="hint">key id {key.key_id}</span>
              </div>
            ) : (
              <span className="hint">{keyRes.error ?? "Loading…"}</span>
            )}
            {key && (
              key.publishing ? (
                <p className="hint" style={{ margin: 0 }}>
                  <span className="badge ok">Automatic copies on</span> Every checkpoint is also committed to the operator&apos;s private GitHub repository within seconds.
                </p>
              ) : (
                <p className="hint" style={{ margin: 0 }}>
                  Automatic copies are off: download checkpoints regularly, or ask the operator to set <code>CHECKPOINT_PUBLISH_REPO</code> (runbook: &quot;Publish checkpoints to GitHub&quot;).
                </p>
              )
            )}
          </section>

          <div className="spread" style={{ margin: "16px 0 12px" }}>
            <div className="row" aria-live="polite">
              <button type="button" className="primary" onClick={create} disabled={busy}>
                {busy ? "Verifying and signing…" : "Create checkpoint now"}
              </button>
              {message && <span className={message.ok ? "badge ok" : "error"}>{message.text}</span>}
            </div>
            <button type="button" disabled={checkpoints.length === 0}
              onClick={() => download(`${fileBase}.json`, checkpoints)}>
              Download all ({checkpoints.length})
            </button>
          </div>

          {error && <p className="error" role="alert">{error}</p>}
          <div className="table-wrap">
            <table>
              <caption className="skip">Signed checkpoints, newest first.</caption>
              <thead>
                <tr><th scope="col">Seq</th><th scope="col">Signed</th><th scope="col">Head hash</th><th scope="col">Key</th><th scope="col"><span className="skip">Actions</span></th></tr>
              </thead>
              <tbody>
                {checkpoints.map((c) => (
                  <tr key={`${c.seq}-${c.key_id}`}>
                    <td className="mono">{c.seq}</td>
                    <td title={c.issued_at}>{formatTime(c.issued_at)}</td>
                    <td className="mono" title={c.head_hash}>{shortHash(c.head_hash)}</td>
                    <td className="mono">{c.key_id}</td>
                    <td><button type="button" onClick={() => download(`${fileBase}-seq-${c.seq}.json`, c)}>Download</button></td>
                  </tr>
                ))}
                {data && checkpoints.length === 0 && (
                  <tr><td colSpan={5} className="empty">No checkpoints yet. Create one, or wait for the hourly run after new events.</td></tr>
                )}
              </tbody>
            </table>
          </div>

          <section className="card stack" style={{ marginTop: 16 }} aria-labelledby="cp-verify">
            <h2 id="cp-verify" style={{ margin: 0 }}>Check offline</h2>
            <ol style={{ margin: 0 }}>
              <li>On the <strong>Events</strong> tab, choose <strong>Export all (NDJSON)</strong>.</li>
              <li>On your own computer, with Go installed, in a copy of the Catena repository, run:</li>
            </ol>
            <pre className="code"><code>{`go run ./cmd/catena-verify \\
  -export catena-*.ndjson \\
  -checkpoint ${fileBase}.json \\
  -public-key ${key?.public_key ?? "<public key above>"}`}</code></pre>
            <p className="hint" style={{ margin: 0 }}>
              It recomputes every hash and checks each saved checkpoint against the export. Exit code 0 means everything matched.
            </p>
          </section>
        </>
      )}
    </>
  );
}

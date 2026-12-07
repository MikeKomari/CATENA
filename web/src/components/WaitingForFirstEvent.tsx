"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { api, errorText } from "@/lib/api";
import { formatTime } from "@/lib/format";
import type { AuditEvent, EnvironmentStatus } from "@/lib/types";

/** Polls the status endpoint every 2 seconds until the app's first event arrives. */
export function WaitingForFirstEvent({ appId, envId }: { appId: string; envId: string }) {
  const [status, setStatus] = useState<EnvironmentStatus | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [sending, setSending] = useState(false);
  const done = Boolean(status?.first_app_event_at);

  useEffect(() => {
    if (done) return;
    let stop = false;
    const poll = async () => {
      try {
        const s = await api<EnvironmentStatus>(`/v1/environments/${envId}/status`);
        if (!stop) {
          setStatus(s);
          setError(null);
        }
      } catch (e) {
        if (!stop) setError(errorText(e));
      }
    };
    void poll();
    const t = setInterval(poll, 2000);
    return () => {
      stop = true;
      clearInterval(t);
    };
  }, [envId, done]);

  const sendTest = async () => {
    setSending(true);
    try {
      await api<AuditEvent>(`/v1/environments/${envId}/test-event`, { method: "POST" });
      setStatus(await api<EnvironmentStatus>(`/v1/environments/${envId}/status`));
    } catch (e) {
      setError(errorText(e));
    } finally {
      setSending(false);
    }
  };

  return (
    <div className="stack">
      <div className={`card waiting${done ? " notice ok" : ""}`} aria-live="polite">
        <span className={`pulse${done ? " ok" : ""}`} aria-hidden="true" />
        <div>
          {done ? (
            <>
              <strong>First event received from your app.</strong>{" "}
              <span>at {formatTime(status?.first_app_event_at)}</span>
            </>
          ) : (
            <>
              <strong>Waiting for your first event…</strong>
              <div className="hint">Checking every 2 seconds. Run your app with the snippet above.</div>
            </>
          )}
          {status && status.event_count > 0 && !done && (
            <div className="hint">Test event received ({status.event_count} event{status.event_count === 1 ? "" : "s"} so far). Now send one from your app.</div>
          )}
        </div>
      </div>
      {error && <p className="error">{error}</p>}
      <div className="row">
        <button type="button" onClick={sendTest} disabled={sending}>
          {sending ? "Sending…" : "Send test event"}
        </button>
        <Link className="button" href={`/apps/${appId}/env/${envId}/events`}>
          View events
        </Link>
      </div>
    </div>
  );
}

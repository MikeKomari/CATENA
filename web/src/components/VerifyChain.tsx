"use client";

import { useState } from "react";
import { api, errorText } from "@/lib/api";
import type { VerifyResult } from "@/lib/types";

const REASONS: Record<NonNullable<VerifyResult["reason"]>, string> = {
  gap: "an event is missing",
  prev_hash_mismatch: "the link to the previous event does not match",
  hash_mismatch: "the event's contents no longer match its hash",
  head_mismatch: "the chain's last event does not match the stored chain head",
};

export function VerifyChain({ envId }: { envId: string }) {
  const [result, setResult] = useState<VerifyResult | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  return (
    <div className="row" aria-live="polite">
      <button
        type="button"
        disabled={busy}
        onClick={async () => {
          setBusy(true);
          setError(null);
          try {
            setResult(await api<VerifyResult>(`/v1/environments/${envId}/chain/verify`));
          } catch (e) {
            setError(errorText(e));
          } finally {
            setBusy(false);
          }
        }}
      >
        {busy ? "Verifying…" : "Verify chain"}
      </button>
      {result?.ok && <span className="badge ok">Chain OK · {result.checked} events checked</span>}
      {result && !result.ok && (
        <span className="badge bad">
          Broken at seq {result.broken_seq}: {result.reason ? REASONS[result.reason] : "unknown"}
        </span>
      )}
      {error && <span className="error">{error}</span>}
    </div>
  );
}

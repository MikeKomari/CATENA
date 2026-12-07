"use client";

import { useId, useState } from "react";
import { CopyButton } from "./CopyButton";

/** Shows a new key once. The caller must not keep the key after onDone. */
export function KeyReveal({ apiKey, envVar, onDone }: { apiKey: string; envVar: string; onDone: () => void }) {
  const [stored, setStored] = useState(false);
  const checkId = useId();
  return (
    <div className="stack">
      <div className="notice warn" role="alert">
        <strong>Copy this key now. It will not be shown again.</strong> Catena keeps only a hash of it. If you lose it,
        create a new key and revoke this one.
      </div>
      <div>
        <label>Your API key</label>
        <div className="secret" aria-label="API key">{apiKey}</div>
        <div className="row" style={{ marginTop: 8 }}>
          <CopyButton text={apiKey} label="Copy key" />
          <span className="hint">
            Store it in your backend as <code>{envVar}</code>. Never ship it to a browser or a mobile app.
          </span>
        </div>
      </div>
      <div className="row">
        <input id={checkId} type="checkbox" checked={stored} onChange={(e) => setStored(e.target.checked)} />
        <label htmlFor={checkId} style={{ margin: 0 }}>I&apos;ve stored this key somewhere safe</label>
      </div>
      <button type="button" className="primary" disabled={!stored} onClick={onDone}>
        Continue
      </button>
    </div>
  );
}

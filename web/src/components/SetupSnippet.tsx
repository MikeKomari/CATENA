"use client";

import { useState } from "react";
import { CopyButton } from "./CopyButton";

function sdkSnippet(apiUrl: string) {
  return `// npm install @mikekomari/catena
import { createAuditClient } from "@mikekomari/catena";

const audit = createAuditClient({
  apiKey: process.env.CATENA_API_KEY!,
  endpoint: "${apiUrl}",
});

audit.record({
  actor: { type: "user", id: "user_42" },
  action: "user.login",
  target: { type: "session", id: "sess_1" },
  outcome: "success",
});

await audit.flush(); // call on shutdown`;
}

function curlSnippet(apiUrl: string) {
  return `curl -sS -X POST ${apiUrl}/v1/events \\
  -H "Authorization: Bearer $CATENA_API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{"events":[{
    "event_id":"'"$(uuidgen | tr A-Z a-z)"'",
    "occurred_at":"'"$(date -u +%Y-%m-%dT%H:%M:%SZ)"'",
    "actor":{"type":"user","id":"user_42"},
    "action":"user.login",
    "target":{"type":"session","id":"sess_1"},
    "outcome":"success"}]}'`;
}

const TABS = [
  { id: "sdk", label: "TypeScript SDK", make: sdkSnippet },
  { id: "curl", label: "curl", make: curlSnippet },
] as const;

export function SetupSnippet({ apiUrl }: { apiUrl: string }) {
  const [active, setActive] = useState<(typeof TABS)[number]["id"]>("sdk");
  const tab = TABS.find((t) => t.id === active) ?? TABS[0];
  const code = tab.make(apiUrl);
  return (
    <div>
      <p className="hint">
        Set <code>CATENA_API_KEY</code> in your app&apos;s environment, then send an event:
      </p>
      <div className="tabs" role="tablist" aria-label="Setup snippet">
        {TABS.map((t) => (
          <button
            key={t.id}
            type="button"
            role="tab"
            id={`tab-${t.id}`}
            aria-selected={t.id === active}
            aria-controls={`panel-${t.id}`}
            onClick={() => setActive(t.id)}
          >
            {t.label}
          </button>
        ))}
      </div>
      <div className="tabpanel" role="tabpanel" id={`panel-${tab.id}`} aria-labelledby={`tab-${tab.id}`}>
        <pre className="code"><code>{code}</code></pre>
        <CopyButton text={code} className="copy" />
      </div>
    </div>
  );
}

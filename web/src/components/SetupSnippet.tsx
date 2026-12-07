"use client";

import Link from "next/link";
import { useState } from "react";
import { AUDIT_LIB, INSTALL, NODE_EXAMPLE, ROUTE_HANDLER_EXAMPLE, aiPrompt, curlExample, envExample } from "@/lib/integration";
import { CopyButton } from "./CopyButton";

function nextjs(apiUrl: string) {
  return `# 1. Install
${INSTALL} server-only

# 2. Environment (.env.local and Vercel)
${envExample(apiUrl)}

// 3. lib/audit.ts
${AUDIT_LIB}

// 4. Use it, e.g. app/api/login/route.ts
${ROUTE_HANDLER_EXAMPLE}`;
}

const TABS = [
  { id: "ai", label: "AI assistant", make: aiPrompt, note: "Paste into Claude Code, Cursor or similar, inside your project." },
  { id: "next", label: "Next.js (Vercel)", make: nextjs, note: "Events are sent after the response with after(), so Vercel does not drop them." },
  { id: "node", label: "Node.js server", make: (u: string) => `// CATENA_ENDPOINT=${u}\n${NODE_EXAMPLE}`, note: "For long-running servers such as Express or Fastify." },
  { id: "curl", label: "curl", make: curlExample, note: "Any language: one HTTP request per batch of 1 to 100 events." },
] as const;

export function SetupSnippet({ apiUrl }: { apiUrl: string }) {
  const [active, setActive] = useState<(typeof TABS)[number]["id"]>("ai");
  const tab = TABS.find((t) => t.id === active) ?? TABS[0];
  const code = tab.make(apiUrl);
  return (
    <div>
      <p className="hint">
        Set <code>CATENA_API_KEY</code> and <code>CATENA_ENDPOINT</code> in your app&apos;s server environment, then send an
        event. Full guide: <Link href="/docs">Docs</Link>.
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
        <p className="hint">{tab.note}</p>
        <pre className={tab.id === "ai" ? "code wrap snippet-scroll" : "code snippet-scroll"}><code>{code}</code></pre>
        <CopyButton text={code} className="copy" label={tab.id === "ai" ? "Copy prompt" : "Copy"} />
      </div>
    </div>
  );
}

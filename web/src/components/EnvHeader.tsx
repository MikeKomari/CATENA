"use client";

import Link from "next/link";
import { useApiGet } from "./useLoad";
import type { App, Environment, Page } from "@/lib/types";

const TABS = [
  { id: "events", label: "Events" },
  { id: "checkpoints", label: "Checkpoints" },
  { id: "keys", label: "Keys" },
  { id: "setup", label: "Setup" },
] as const;

export function EnvHeader({ appId, envId, current }: { appId: string; envId: string; current: (typeof TABS)[number]["id"] }) {
  const { data } = useApiGet<[App, Page<Environment>]>(`/v1/apps/${appId}`, `/v1/apps/${appId}/environments?limit=200`);
  const app = data?.[0];
  const env = data?.[1].data.find((e) => e.id === envId);
  return (
    <>
      <div className="crumbs">
        <Link href="/apps">Apps</Link> / <Link href={`/apps/${appId}`}>{app?.name ?? "…"}</Link> / {env?.name ?? "…"}
      </div>
      <div className="row" style={{ marginBottom: 16 }}>
        <h1 style={{ margin: 0 }}>{app?.name ?? "…"} · {env?.name ?? "…"}</h1>
        {env && <span className={`badge${env.kind === "live" ? " live" : ""}`}>{env.kind}</span>}
      </div>
      {app && (
        <nav className="tabs" aria-label="Environment" style={{ marginBottom: 20 }}>
          {/* The self-audit app has no keys or setup, but its chain is checkpointed too. */}
          {TABS.filter((t) => !app.is_system || t.id === "events" || t.id === "checkpoints").map((t) => (
            <Link key={t.id} href={`/apps/${appId}/env/${envId}/${t.id}`} role="tab"
              aria-selected={t.id === current} className="button" style={{ border: "none", borderBottom: t.id === current ? "2px solid var(--accent)" : "2px solid transparent", borderRadius: 0 }}>
              {t.label}
            </Link>
          ))}
        </nav>
      )}
    </>
  );
}

"use client";

import Link from "next/link";
import { useState, type FormEvent } from "react";
import { api, errorText } from "@/lib/api";
import type { AppCreated, EnvironmentKind } from "@/lib/types";
import { KeyReveal } from "./KeyReveal";
import { SetupSnippet } from "./SetupSnippet";
import { WaitingForFirstEvent } from "./WaitingForFirstEvent";

type Step = "details" | "key" | "setup";
const STEPS: { id: Step; label: string }[] = [
  { id: "details", label: "1. Name your app" },
  { id: "key", label: "2. Store the key" },
  { id: "setup", label: "3. Send an event" },
];

export function NewAppWizard({ apiUrl }: { apiUrl: string }) {
  const [step, setStep] = useState<Step>("details");
  const [name, setName] = useState("");
  const [envName, setEnvName] = useState("prod");
  const [kind, setKind] = useState<EnvironmentKind>("live");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [created, setCreated] = useState<AppCreated | null>(null);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      const res = await api<AppCreated>("/v1/apps", {
        method: "POST",
        body: { name, environment: { name: envName, kind } },
      });
      setCreated(res);
      setStep("key");
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <div className="crumbs"><Link href="/apps">Apps</Link> / New app</div>
      <h1>Add an app</h1>
      <ol className="steps">
        {STEPS.map((s) => (
          <li key={s.id} aria-current={s.id === step ? "step" : undefined}>{s.label}</li>
        ))}
      </ol>

      {step === "details" && (
        <form className="card" onSubmit={submit} style={{ maxWidth: 520 }}>
          <div className="field">
            <label htmlFor="app-name">App name</label>
            <input id="app-name" type="text" required maxLength={100} value={name} autoFocus
              onChange={(e) => setName(e.target.value)} style={{ width: "100%" }} />
          </div>
          <div className="row">
            <div className="field">
              <label htmlFor="env-name">Environment</label>
              <input id="env-name" type="text" required pattern="[a-z0-9]([a-z0-9\-]{0,30}[a-z0-9])?" value={envName}
                onChange={(e) => setEnvName(e.target.value)} />
              <div className="hint">For example prod, staging, dev.</div>
            </div>
            <div className="field">
              <label htmlFor="env-kind">Kind</label>
              <select id="env-kind" value={kind} onChange={(e) => setKind(e.target.value as EnvironmentKind)}>
                <option value="live">live (real records)</option>
                <option value="test">test</option>
              </select>
              <div className="hint">Test and live events never share a chain.</div>
            </div>
          </div>
          {error && <p className="error" role="alert">{error}</p>}
          <button type="submit" className="primary" disabled={busy || !name.trim()}>
            {busy ? "Creating…" : "Create app and key"}
          </button>
        </form>
      )}

      {step === "key" && created && (
        <div className="card" style={{ maxWidth: 680 }}>
          <KeyReveal apiKey={created.key.key} envVar={created.key.env_var} onDone={() => setStep("setup")} />
        </div>
      )}

      {step === "setup" && created && (
        <div className="stack" style={{ maxWidth: 760 }}>
          <div className="card">
            <h2 style={{ marginTop: 0 }}>{created.app.name} · {created.environment.name}</h2>
            <SetupSnippet apiUrl={apiUrl} />
          </div>
          <WaitingForFirstEvent appId={created.app.id} envId={created.environment.id} />
        </div>
      )}
    </>
  );
}

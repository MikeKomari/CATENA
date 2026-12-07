import type { Metadata } from "next";
import { CopyButton } from "@/components/CopyButton";
import { GuideBlocks } from "@/components/GuideBlocks";
import { aiPrompt, guide } from "@/lib/integration";
import { publicApiUrl } from "@/lib/server-config";

export const dynamic = "force-dynamic";
export const metadata: Metadata = { title: "Integrate · Catena Audit" };

export default function DocsPage() {
  const endpoint = publicApiUrl();
  const sections = guide(endpoint);
  const prompt = aiPrompt(endpoint);
  return (
    <article className="doc">
      <h1>Integrate Catena Audit</h1>
      <p className="sub">Add audit logging to a Next.js app on Vercel in about five minutes.</p>

      <section className="card ai" aria-labelledby="ai">
        <h2 id="ai">Using an AI coding assistant?</h2>
        <p>
          Copy this prompt into Claude Code, Cursor or similar inside your project. It contains the steps, the helper file
          and the rules below, with this Catena&apos;s address filled in. It never contains your key.
        </p>
        <div className="row">
          <CopyButton text={prompt} label="Copy prompt" className="primary" />
          <a href="/llms.txt">Plain-text guide for assistants (/llms.txt)</a>
        </div>
        <details>
          <summary>Show the prompt</summary>
          <pre className="code wrap"><code>{prompt}</code></pre>
        </details>
      </section>

      <nav aria-label="On this page" className="toc">
        <ul>{sections.map((s) => <li key={s.id}><a href={`#${s.id}`}>{s.title}</a></li>)}</ul>
      </nav>

      {sections.map((s) => (
        <section key={s.id} aria-labelledby={s.id}>
          <h2 id={s.id}>{s.title}</h2>
          <GuideBlocks blocks={s.blocks} />
        </section>
      ))}
    </article>
  );
}

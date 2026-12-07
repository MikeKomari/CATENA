import { aiPrompt, guideMarkdown } from "@/lib/integration";
import { publicApiUrl } from "@/lib/server-config";

export const dynamic = "force-dynamic";

// Plain-text guide for AI coding assistants. Holds no secrets: only this
// install's public ingest address.
export function GET() {
  const endpoint = publicApiUrl();
  const body = `# Catena Audit\n\n> Tamper-evident audit log. Integration guide and agent instructions.\n\n## Instructions for coding agents\n\n${aiPrompt(endpoint)}\n\n${guideMarkdown(endpoint)}`;
  return new Response(body, { headers: { "Content-Type": "text/plain; charset=utf-8", "Cache-Control": "public, max-age=300" } });
}

// Sends a short, realistic session to Catena Audit: a failed and a successful
// sign-in, a settings change and a delete.
//
//   CATENA_API_KEY=ctn_test_… CATENA_ENDPOINT=http://localhost:8080 npm start
import { createAuditClient } from "@mikekomari/catena";

const apiKey = process.env.CATENA_API_KEY;
const endpoint = process.env.CATENA_ENDPOINT ?? "http://localhost:8080";
if (!apiKey) {
  console.error("Set CATENA_API_KEY to the key shown when you created the environment.");
  process.exit(1);
}

let dropped = 0;
const audit = createAuditClient({
  apiKey,
  endpoint,
  onDrop: (event, reason, problem) => {
    dropped++;
    console.error(`dropped ${event.action} (${reason})${problem?.detail ? `: ${problem.detail}` : ""}`);
  },
  onError: (err) => console.error(err.message),
});

const ana = { type: "user", id: "usr_1042", display: "ana@example.com" };
const ctx = { ip: "203.0.113.7", user_agent: "Mozilla/5.0 (Macintosh)", request_id: `req_${Date.now()}` };

audit.record({
  actor: ana,
  action: "user.login",
  target: { type: "user", id: ana.id },
  outcome: "failure",
  context: ctx,
  metadata: { method: "password", reason: "wrong_password" },
});
audit.record({
  actor: ana,
  action: "user.login",
  target: { type: "user", id: ana.id },
  outcome: "success",
  context: ctx,
  metadata: { method: "password", mfa: "totp" },
});
audit.record({
  actor: ana,
  action: "settings.update",
  target: { type: "workspace", id: "ws_77", display: "Acme billing" },
  outcome: "success",
  context: ctx,
  metadata: { field: "invoice_email", from: "billing@acme.test", to: "finance@acme.test" },
});
audit.record({
  actor: ana,
  action: "invoice.delete",
  target: { type: "invoice", id: "inv_2026_0193", display: "INV-2026-0193" },
  outcome: "success",
  context: ctx,
  metadata: { amount_cents: 129900, currency: "EUR" },
});

await audit.shutdown({ timeoutMs: 10_000 });
const s = audit.stats();
console.log(`sent=${s.sent} duplicates=${s.duplicates} dropped=${dropped} still_queued=${s.queued}`);
process.exit(s.queued === 0 && dropped === 0 ? 0 : 1);

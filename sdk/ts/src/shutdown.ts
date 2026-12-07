import type { AuditClient } from "./client.js";

/**
 * Flush queued events when the process is asked to stop (SIGTERM, SIGINT) or
 * runs out of work (beforeExit). After flushing on a signal, the signal is
 * re-raised so the process exits the way it would have without this helper.
 * Returns a function that removes the hooks.
 */
export function flushOnShutdown(
  client: AuditClient,
  options: { timeoutMs?: number; signals?: NodeJS.Signals[] } = {},
): () => void {
  const timeoutMs = options.timeoutMs ?? 5000;
  const signals = options.signals ?? ["SIGTERM", "SIGINT"];
  let flushing = false;

  const onSignal = (signal: NodeJS.Signals) => {
    if (flushing) return;
    flushing = true;
    void client.shutdown({ timeoutMs }).finally(() => {
      remove();
      process.kill(process.pid, signal);
    });
  };
  const onBeforeExit = () => {
    if (flushing || client.stats().queued === 0) return;
    void client.flush({ timeoutMs });
  };
  const remove = () => {
    for (const s of signals) process.off(s, onSignal);
    process.off("beforeExit", onBeforeExit);
  };
  for (const s of signals) process.on(s, onSignal);
  process.on("beforeExit", onBeforeExit);
  return remove;
}

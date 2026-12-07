export { createAuditClient, BrowserNotSupportedError, type AuditClient } from "./client.js";
export { flushOnShutdown } from "./shutdown.js";
export { uuidv7 } from "./uuid.js";
export type {
  Actor,
  Target,
  EventContext,
  AuditEventInput,
  WireEvent,
  DropReason,
  Problem,
  ClientOptions,
  ClientStats,
} from "./types.js";

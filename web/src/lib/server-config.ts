import "server-only";

/** The API address apps use for ingest, shown in setup snippets. Read at request time. */
export function publicApiUrl(): string {
  return (process.env.PUBLIC_API_URL ?? "http://localhost:8080").replace(/\/+$/, "");
}

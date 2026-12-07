import type { Problem } from "./types";

export class ApiError extends Error {
  readonly status: number;
  readonly problem: Problem | undefined;

  constructor(status: number, problem?: Problem) {
    super(problem?.detail || problem?.title || `Request failed (${status})`);
    this.status = status;
    this.problem = problem;
  }

  /** Field errors joined for display. */
  get fieldMessages(): string[] {
    return (this.problem?.errors ?? []).map((e) => (e.field ? `${e.field}: ${e.message}` : e.message));
  }
}

/** Calls the API through the dashboard's own origin (same-origin proxy). */
export async function api<T>(path: string, init: { method?: string; body?: unknown } = {}): Promise<T> {
  const res = await fetch(path, {
    method: init.method ?? "GET",
    credentials: "same-origin",
    headers: init.body === undefined ? undefined : { "Content-Type": "application/json" },
    body: init.body === undefined ? undefined : JSON.stringify(init.body),
    cache: "no-store",
  });
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  const data: unknown = text ? JSON.parse(text) : undefined;
  if (!res.ok) {
    if (res.status === 401 && typeof window !== "undefined" && !path.startsWith("/v1/me")) {
      // eslint-disable-next-line @next/next/no-location-assign-relative-destination -- a full reload clears client state
      window.location.href = "/signin";
    }
    throw new ApiError(res.status, data as Problem | undefined);
  }
  return data as T;
}

export function errorText(err: unknown): string {
  if (err instanceof ApiError) {
    const fields = err.fieldMessages;
    return fields.length ? `${err.message} ${fields.join("; ")}` : err.message;
  }
  return err instanceof Error ? err.message : String(err);
}

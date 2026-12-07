import { NextResponse, type NextRequest } from "next/server";

// Same-origin proxy (ADR 0008): the browser only talks to the dashboard's
// origin; /v1/* and /auth/* are forwarded to the Go API, so the session cookie
// stays SameSite=Lax and the API needs no CORS.
const API_URL = process.env.API_INTERNAL_URL ?? "http://localhost:8080";
const SESSION_COOKIE = "catena_session";

// Local development only (ADR 0009): sign in as the dev user with no click.
const DEV_SESSION_TOKEN =
  process.env.APP_ENV === "production" ? undefined : process.env.DEV_SESSION_TOKEN || undefined;

export function proxy(request: NextRequest) {
  const target = new URL(request.nextUrl.pathname + request.nextUrl.search, API_URL);
  const headers = new Headers(request.headers);
  if (DEV_SESSION_TOKEN && !request.cookies.has(SESSION_COOKIE)) {
    const existing = headers.get("cookie");
    const dev = `${SESSION_COOKIE}=${DEV_SESSION_TOKEN}`;
    headers.set("cookie", existing ? `${existing}; ${dev}` : dev);
  }
  return NextResponse.rewrite(target, { request: { headers } });
}

export const config = {
  matcher: ["/v1/:path*", "/auth/:path*"],
};

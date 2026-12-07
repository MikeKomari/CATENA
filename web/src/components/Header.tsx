"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { api } from "@/lib/api";
import type { Me } from "@/lib/types";

export function Header() {
  const [me, setMe] = useState<Me | null>(null);
  useEffect(() => {
    api<Me>("/v1/me").then(setMe, () => setMe(null));
  }, []);
  return (
    <header className="top">
      <Link href="/apps" className="brand">Catena Audit</Link>
      {me && (
        <div className="who">
          <span>{me.user.login}</span>
          <button
            type="button"
            onClick={async () => {
              await api("/auth/logout", { method: "POST" }).catch(() => undefined);
              // eslint-disable-next-line @next/next/no-location-assign-relative-destination -- a full reload clears client state
              window.location.href = "/signin";
            }}
          >
            Sign out
          </button>
        </div>
      )}
    </header>
  );
}

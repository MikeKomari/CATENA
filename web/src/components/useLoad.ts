"use client";

import { useEffect, useState } from "react";
import { api, errorText } from "@/lib/api";

type State<T> = { key: string; data?: T; error: string | null };

/**
 * Fetches one or more API paths (in parallel) and refetches when the paths
 * change or reload() is called. State is only set from async callbacks.
 */
export function useApiGet<T extends unknown[]>(...paths: { [K in keyof T]: string }) {
  const [version, setVersion] = useState(0);
  const key = `${paths.join("|")}#${version}`;
  const [state, setState] = useState<State<T>>({ key: "", error: null });

  useEffect(() => {
    let cancelled = false;
    const all = key.slice(0, key.lastIndexOf("#")).split("|");
    Promise.all(all.map((p) => api<unknown>(p))).then(
      (data) => !cancelled && setState({ key, data: data as T, error: null }),
      (e: unknown) => !cancelled && setState((s) => ({ ...s, key, error: errorText(e) })),
    );
    return () => {
      cancelled = true;
    };
  }, [key]);

  return {
    data: state.data,
    error: state.error,
    loading: state.key !== key,
    reload: () => setVersion((v) => v + 1),
  };
}

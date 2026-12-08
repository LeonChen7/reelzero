"use client";

import { useEffect, useRef, useState } from "react";
import type { MetricsSnapshot, Span } from "./xray-types";

/** Polls one trace from Jaeger. Keeps polling for a while, because spans from
 *  asynchronous work (Kafka consumers) arrive after the request has finished. */
export function useTrace(traceId: string | null | undefined, watchMs = 12000) {
  const [spans, setSpans] = useState<Span[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    setSpans(null);
    setError("");
    if (!traceId) return;
    let stop = false;
    const started = Date.now();
    const tick = async () => {
      try {
        const r = await fetch(`/api/xray/trace/${traceId}`, { cache: "no-store" });
        const j = await r.json();
        if (!r.ok) setError(j.error ?? "trace lookup failed");
        else if (j.found) setSpans(j.spans);
      } catch {
        setError("trace lookup failed");
      }
      if (!stop && Date.now() - started < watchMs) setTimeout(tick, 900);
    };
    tick();
    return () => {
      stop = true;
    };
  }, [traceId, watchMs]);
  return { spans, error };
}

export interface MetricsState {
  now: MetricsSnapshot | null;
  prev: MetricsSnapshot | null;
  /** per-second series for the last 30 s: total requests and rejected ones */
  history: { requests: number; rejected: number }[];
  /** breaker deltas over the last ~5 s, by method */
  breakerRecent: Map<string, { ok: number; failure: number; rejected: number }>;
}

/** Polls /api/xray/metrics once a second and derives rates from consecutive snapshots. */
export function useMetrics(): MetricsState {
  const [state, setState] = useState<MetricsState>({ now: null, prev: null, history: [], breakerRecent: new Map() });
  const window5 = useRef<MetricsSnapshot[]>([]);
  useEffect(() => {
    let stop = false;
    const tick = async () => {
      try {
        const r = await fetch("/api/xray/metrics", { cache: "no-store" });
        const snap: MetricsSnapshot = await r.json();
        window5.current = [...window5.current, snap].slice(-6);
        setState((s) => {
          const prev = s.now;
          const history = [...s.history];
          if (prev) {
            const dt = Math.max(0.2, (snap.at - prev.at) / 1000);
            history.push({
              requests: Math.max(0, (snap.requests - prev.requests) / dt),
              rejected: Math.max(0, (snap.rateLimited - prev.rateLimited) / dt),
            });
          }
          const oldest = window5.current[0];
          const breakerRecent = new Map<string, { ok: number; failure: number; rejected: number }>();
          for (const b of snap.breakers) {
            const o = oldest.breakers.find((x) => x.method === b.method) ?? { ok: 0, failure: 0, rejected: 0 };
            breakerRecent.set(b.method, { ok: b.ok - o.ok, failure: b.failure - o.failure, rejected: b.rejected - o.rejected });
          }
          return { now: snap, prev, history: history.slice(-30), breakerRecent };
        });
      } catch {}
      if (!stop) setTimeout(tick, 1000);
    };
    tick();
    return () => {
      stop = true;
    };
  }, []);
  return state;
}

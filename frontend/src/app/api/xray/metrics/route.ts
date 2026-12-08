import { NextResponse } from "next/server";
import { first, parseProm, sum, type Sample } from "@/lib/prom";
import { kafkaLag } from "@/lib/kafka-lag";
import type { BreakerSample, MetricsSnapshot, ServiceSample } from "@/lib/xray-types";

// Scrapes every service's /metrics endpoint plus Kafka, and returns one
// snapshot. The browser diffs consecutive snapshots to get rates.
export const dynamic = "force-dynamic";

const TARGETS = (
  process.env.METRICS_TARGETS ??
  "gateway=127.0.0.1:9100,user=127.0.0.1:9101,video=127.0.0.1:9102,interaction=127.0.0.1:9103,communication=127.0.0.1:9104"
)
  .split(",")
  .map((t) => t.split("=").map((x) => x.trim()) as [string, string]);

async function scrape(hostPort: string): Promise<Sample[] | null> {
  try {
    const res = await fetch(`http://${hostPort}/metrics`, { cache: "no-store", signal: AbortSignal.timeout(800) });
    return res.ok ? parseProm(await res.text()) : null;
  } catch {
    return null;
  }
}

const isShedCode = (l: Record<string, string>) => l.code === "8" || l.code === "ResourceExhausted";

export async function GET() {
  const [scraped, kafka] = await Promise.all([
    Promise.all(TARGETS.map(async ([name, hp]) => [name, await scrape(hp)] as const)),
    kafkaLag(),
  ]);
  const by = Object.fromEntries(scraped);

  const services: ServiceSample[] = scraped.map(([name, s]) => ({
    name,
    up: s !== null,
    cpuSeconds: s ? (first(s, "process_cpu_seconds_total") ?? null) : null,
    shed: s
      ? sum(s, "rpc_server_requests_code_total", isShedCode) +
        sum(s, "http_server_requests_code_total", (l) => l.code === "503")
      : 0,
  }));

  const gw = by.gateway ?? [];
  const breakerMap = new Map<string, BreakerSample>();
  for (const s of gw.filter((x) => x.name === "reelzero_gateway_breaker_calls_total")) {
    const method = s.labels.method ?? "?";
    const b = breakerMap.get(method) ?? { method, ok: 0, failure: 0, rejected: 0 };
    const outcome = s.labels.outcome as "ok" | "failure" | "rejected";
    if (outcome in b) b[outcome] += s.value;
    breakerMap.set(method, b);
  }

  const inter = by.interaction;
  const snapshot: MetricsSnapshot = {
    at: Date.now(),
    services,
    requests: sum(gw, "http_server_requests_code_total"),
    rateLimited: sum(gw, "reelzero_gateway_rate_limited_total"),
    breakers: [...breakerMap.values()].sort((a, b) => a.method.localeCompare(b.method)),
    fanout: {
      inboxesTotal: sum(gw, "reelzero_gateway_fanout_inboxes_total"),
      lastInboxes: first(gw, "reelzero_gateway_fanout_last", (l) => l.field === "inboxes") ?? 0,
      lastMs: first(gw, "reelzero_gateway_fanout_last", (l) => l.field === "ms") ?? 0,
    },
    syncer: inter
      ? {
          lastRun: first(inter, "reelzero_like_syncer_last_run_seconds") ?? 0,
          interval: first(inter, "reelzero_like_syncer_interval_seconds") ?? 5,
          flushedLikes: sum(inter, "reelzero_like_syncer_flushed_videos_total", (l) => l.kind === "like"),
        }
      : null,
    kafka,
  };
  return NextResponse.json(snapshot);
}

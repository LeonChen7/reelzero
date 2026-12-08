import { NextResponse } from "next/server";
import type { Span } from "@/lib/xray-types";

// Looks up one trace in Jaeger and returns it in a flat, browser-friendly shape.
const JAEGER_URL = process.env.JAEGER_URL ?? "http://127.0.0.1:16686";
const KEEP_TAGS = new Set([
  "db.statement",
  "db.sql.table",
  "messaging.destination.name",
  "messaging.source.name",
  "fanout.followers",
  "http.status_code",
  "rpc.grpc.status_code",
  "redis.cmd",
  "redis.cmds",
]);

export const dynamic = "force-dynamic";

interface JaegerTag {
  key: string;
  value: unknown;
}
interface JaegerSpan {
  spanID: string;
  operationName: string;
  references?: { refType: string; spanID: string }[];
  startTime: number; // µs
  duration: number; // µs
  processID: string;
  tags?: JaegerTag[];
}

export async function GET(_req: Request, { params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  if (!/^[0-9a-f]{32}$/i.test(id)) return NextResponse.json({ error: "bad trace id" }, { status: 400 });

  let res: Response;
  try {
    res = await fetch(`${JAEGER_URL}/api/traces/${id}`, { cache: "no-store", signal: AbortSignal.timeout(2500) });
  } catch {
    return NextResponse.json({ error: `Jaeger is not reachable at ${JAEGER_URL} (make infra-up)` }, { status: 502 });
  }
  if (res.status === 404) return NextResponse.json({ found: false, spans: [] });
  const body = await res.json().catch(() => null);
  const trace = body?.data?.[0];
  if (!trace) return NextResponse.json({ found: false, spans: [] });

  const processes: Record<string, { serviceName: string }> = trace.processes ?? {};
  const spans: Span[] = (trace.spans as JaegerSpan[]).map((s) => {
    const tags = Object.fromEntries((s.tags ?? []).map((t) => [t.key, t.value]));
    const attrs: Record<string, string> = {};
    for (const [k, v] of Object.entries(tags)) if (KEEP_TAGS.has(k)) attrs[k] = String(v);
    return {
      id: s.spanID,
      parent: s.references?.find((r) => r.refType === "CHILD_OF")?.spanID ?? null,
      service: processes[s.processID]?.serviceName ?? "unknown",
      op: s.operationName,
      start: s.startTime / 1000,
      duration: s.duration / 1000,
      kind: String(tags["span.kind"] ?? "internal"),
      error: tags["error"] === true || tags["otel.status_code"] === "ERROR",
      attrs,
    };
  });
  spans.sort((a, b) => a.start - b.start);
  return NextResponse.json({ found: true, spans });
}

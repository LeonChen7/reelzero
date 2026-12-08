"use client";

import { ms } from "@/lib/format";
import { buildJourney } from "@/lib/journey";
import { useTrace } from "@/lib/useXrayData";
import { isInteresting, selectedRequest, useXray, xray } from "@/lib/xray-store";
import { Badge, Empty, Pill, Row, Section, TONE, tint } from "./parts";

export function TraceTab() {
  const state = useXray();
  const req = selectedRequest(state);
  const { spans, error } = useTrace(req?.traceId);
  const journey = buildJourney(spans ?? []);
  const sync = journey.stops.filter((s) => !s.afterResponse);
  const later = journey.stops.filter((s) => s.afterResponse || s.tone === "async");
  const recent = state.requests.filter(isInteresting).slice(0, 8);
  const failed = req && (req.code !== 0 || req.status >= 400);

  return (
    <>
      {recent.length > 0 && (
        <div className="no-scrollbar -mx-1 flex gap-1.5 overflow-x-auto px-1 pb-0.5" aria-label="Recent requests">
          {recent.map((r) => {
            const on = r.id === req?.id;
            const bad = r.code !== 0 || r.status >= 400;
            return (
              <button
                key={r.id}
                onClick={() => xray.pin(on && state.pinnedId ? null : r.id)}
                className={`flex shrink-0 items-center gap-1.5 rounded-full px-3 py-1.5 text-xs font-semibold ${on ? "bg-text text-black" : "bg-card text-muted hover:text-text"}`}
              >
                <span className="h-1.5 w-1.5 rounded-full" style={{ background: bad ? TONE.guard : TONE.ok }} />
                {r.label}
              </button>
            );
          })}
        </div>
      )}

      {!req ? (
        <Empty>Tap something in the app: like a video, follow someone, open the comments. Each request appears here with the exact path it took through the services.</Empty>
      ) : (
        <div className="flex items-center gap-3 rounded-2xl bg-card px-3.5 py-3">
          <span
            className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full text-sm font-extrabold"
            style={{ color: failed ? TONE.guard : TONE.sync, background: tint(failed ? TONE.guard : TONE.sync, 0.16) }}
          >
            {req.status === 429 ? "!" : req.label.slice(0, 1)}
          </span>
          <div className="min-w-0 flex-1">
            <div className="text-[15px] font-bold">{req.label}</div>
            <div className="mt-0.5 text-[13px] text-muted tnum">
              {ms(journey.root ? journey.total : req.ms)} on the server
              {journey.stops.length > 0 && ` · ${sync.length} stops`}
              {later.length > 0 && ` · ${later.length} after the response`}
            </div>
            <div className="mt-1 truncate font-mono text-xs text-faint">
              {req.method} {req.path} · {req.status}
              {req.code !== 0 && ` · code ${req.code}`}
            </div>
          </div>
        </div>
      )}

      {req && !req.traceId && <Empty>This response carried no trace id. Tracing starts at the gateway; is it running with Telemetry enabled?</Empty>}
      {req?.traceId && error && <Empty>{error}</Empty>}
      {req?.traceId && !error && !spans && <Empty>Collecting spans from the services…</Empty>}

      {sync.length > 0 && (
        <Section title="The journey" aside={`${journey.services} services`}>
          <div className="flex flex-col gap-3">
            {sync.map((s) => (
              <Row
                key={s.id}
                badge={<Badge code={s.code} tone={s.tone} />}
                title={
                  <>
                    <b className="font-bold">{s.who}</b> {s.what}
                  </>
                }
                sub={s.detail ? s.detail : `at ${ms(s.at)}`}
                right={<Pill tone={s.tone === "guard" ? "guard" : undefined} solid={s.tone === "guard"}>{ms(s.took)}</Pill>}
              />
            ))}
          </div>
        </Section>
      )}

      {later.length > 0 && (
        <button
          onClick={() => xray.setTab("pipelines")}
          className="mt-auto flex items-center gap-3 rounded-2xl px-3.5 py-3 text-left text-sm font-semibold"
          style={{ color: TONE.async, background: tint(TONE.async, 0.1) }}
        >
          <span className="flex-1">
            Still travelling: {later.length} more {later.length === 1 ? "step" : "steps"} after the response
          </span>
          <span aria-hidden className="text-lg">›</span>
        </button>
      )}
    </>
  );
}

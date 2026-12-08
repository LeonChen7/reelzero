"use client";

import { useEffect, useState } from "react";
import { ms } from "@/lib/format";
import { buildJourney } from "@/lib/journey";
import { useMetrics, useTrace } from "@/lib/useXrayData";
import { selectedRequest, useXray } from "@/lib/xray-store";
import { Badge, Empty, Pill, Row, Section, TONE } from "./parts";

const TOPIC: Record<string, string> = {
  "video-like-events": "like events",
  "video-hot-score-recalc": "trending updates",
  "tracking-events": "watch activity",
  "video-visit-events": "view events",
};

function useNow(every = 250) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), every);
    return () => clearInterval(t);
  }, [every]);
  return now;
}

export function PipelinesTab() {
  const state = useXray();
  const req = selectedRequest(state);
  const { spans } = useTrace(req?.traceId, 15000);
  const { now: m } = useMetrics();
  const clock = useNow();
  const journey = buildJourney(spans ?? []);
  const asyncStops = journey.stops.filter((s) => s.tone === "async" || s.afterResponse);

  // Likes and saves are buffered in Redis and written to MySQL by the syncer.
  const buffered = !!req && /^\/videos\/[^/]+\/(like|favorite)$/.test(req.path) && req.code === 0;
  let syncer: { done: boolean; label: string } | null = null;
  if (buffered && m?.syncer && m.syncer.lastRun > 0) {
    const interval = m.syncer.interval * 1000;
    const lastRun = m.syncer.lastRun * 1000;
    const done = lastRun > req.at;
    const next = lastRun + Math.ceil((Math.max(clock, req.at) - lastRun) / interval) * interval;
    syncer = done
      ? { done: true, label: `+${ms(lastRun - req.at)}` }
      : { done: false, label: `in ${Math.max(0, (next - clock) / 1000).toFixed(1)} s` };
  }

  const steps = asyncStops.length + (syncer ? 1 : 0);
  const doneSteps = asyncStops.length + (syncer?.done ? 1 : 0);

  const lagByTopic = new Map<string, number>();
  for (const k of m?.kafka ?? []) lagByTopic.set(k.topic, (lagByTopic.get(k.topic) ?? 0) + k.lag);

  return (
    <>
      {steps > 0 && (
        <div className="flex gap-1" aria-label={`${doneSteps} of ${steps} steps done`}>
          {Array.from({ length: steps }, (_, i) => (
            <div key={i} className="relative h-[3px] flex-1 overflow-hidden rounded-sm bg-raised">
              <div className="absolute inset-y-0 left-0 transition-all" style={{ width: i < doneSteps ? "100%" : "45%", background: TONE.async }} />
            </div>
          ))}
        </div>
      )}

      {!req ? (
        <Empty>Like a video and watch what keeps happening after the heart turns red: Kafka events, consumers in other services, and the syncer that finally writes it to MySQL.</Empty>
      ) : steps === 0 ? (
        <Empty>
          <b className="text-text">{req.label}</b> finished entirely inside the request: nothing was queued for later. Likes, saves, follows and
          publishing all leave work behind.
        </Empty>
      ) : (
        <Section title={`After “${req.label}”`}>
          <div className="flex flex-col gap-3">
            {asyncStops.map((s) => (
              <Row
                key={s.id}
                badge={<Badge code={s.code} tone={s.tone === "guard" ? "guard" : "async"} />}
                title={
                  <>
                    <b className="font-bold">{s.who}</b> {s.what}
                  </>
                }
                sub={s.afterResponse ? "after you got the response" : "during the request"}
                right={<Pill>+{ms(s.at)}</Pill>}
              />
            ))}
            {syncer && (
              <Row
                badge={<Badge code="DB" tone="store" />}
                title={
                  <>
                    <b className="font-bold">mysql</b> {syncer.done ? "has it: the syncer wrote it" : "will get it from the syncer"}
                  </>
                }
                sub={`Redis holds the truth; the syncer flushes every ${m?.syncer?.interval ?? 5} s`}
                right={<Pill tone="async" solid={!syncer.done}>{syncer.label}</Pill>}
              />
            )}
          </div>
        </Section>
      )}

      <Section title="Waiting in line" aside="Kafka consumer lag">
        {m?.kafka == null ? (
          <Empty>Kafka isn&apos;t reachable from the web server ({`KAFKA_BROKERS`}).</Empty>
        ) : lagByTopic.size === 0 ? (
          <Empty>No consumer groups yet. They appear once the services have consumed their first event.</Empty>
        ) : (
          <div className="flex flex-wrap gap-2">
            {[...lagByTopic.entries()].map(([topic, lag]) => (
              <div key={topic} className="flex-[1_1_120px] rounded-[14px] bg-card px-3 py-2.5">
                <div className="text-xl font-extrabold tnum" style={{ color: lag > 100 ? TONE.async : "#F5F5F5" }}>
                  {lag.toLocaleString("en-US")}
                </div>
                <div className="mt-0.5 text-xs text-muted">{TOPIC[topic] ?? topic}</div>
              </div>
            ))}
          </div>
        )}
      </Section>

      {m && m.fanout.lastInboxes > 0 && (
        <div className="flex flex-col gap-2.5 rounded-2xl bg-card px-4 py-3.5">
          <div className="flex items-baseline justify-between gap-3">
            <div className="text-[15px] font-bold">Last post reached {m.fanout.lastInboxes.toLocaleString("en-US")} followers&apos; feeds</div>
            <div className="whitespace-nowrap text-[13px] font-bold tnum" style={{ color: TONE.sync }}>
              in {ms(m.fanout.lastMs)}
            </div>
          </div>
          <div className="grid grid-cols-[repeat(24,minmax(0,1fr))] gap-1" aria-hidden>
            {Array.from({ length: Math.min(72, m.fanout.lastInboxes) }, (_, i) => (
              <span key={i} className="aspect-square rounded-full" style={{ background: TONE.sync }} />
            ))}
          </div>
          <div className="text-xs text-muted">
            Publishing pushes the video into every follower&apos;s inbox, so their Following feed is one sorted-set read.
          </div>
        </div>
      )}
    </>
  );
}

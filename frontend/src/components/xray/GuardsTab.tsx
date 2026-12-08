"use client";

import { useState } from "react";
import { useMetrics } from "@/lib/useXrayData";
import { Badge, Empty, Pill, Row, Section, TONE } from "./parts";

const QUOTA = 100; // RateLimit.Quota in app/gateway/api/etc/tiktok-api.yaml

const SERVICE_CODE: Record<string, string> = { gateway: "GW", user: "US", video: "VI", interaction: "IN", communication: "CO" };

const FRIENDLY: Record<string, string> = {
  LikeVideo: "Liking videos",
  CancelLikeVideo: "Unliking videos",
  FavoriteVideo: "Saving videos",
  GetVideosByIDs: "Loading video details",
  Feed: "Building feeds",
  FeedVideo: "Building feeds",
  CreateMessageForInteraction: "Sending notifications",
  CreateMessage: "Sending notifications",
  GetUserInfo: "Loading profiles",
  GetUsersByIDs: "Loading profiles",
  GetInteractionStatus: "Checking what you liked",
  CommentVideo: "Posting comments",
  Subscribe: "Following",
  GetFansList: "Listing followers",
  FeedFanout: "Filling followers' feeds",
  Login: "Logging in",
};

function methodInfo(full: string) {
  const [svc = "", m = full] = full.replace(/^\//, "").split("/");
  const service = svc.split(".")[0];
  return { name: FRIENDLY[m] ?? m.replace(/([a-z])([A-Z])/g, "$1 $2"), service, method: m };
}

export function GuardsTab() {
  const { now, prev, history, breakerRecent } = useMetrics();
  const [stress, setStress] = useState<{ sent: number; ok: number; limited: number; running: boolean } | null>(null);

  async function runStress() {
    const total = 300;
    setStress({ sent: 0, ok: 0, limited: 0, running: true });
    let sent = 0;
    let ok = 0;
    let limited = 0;
    const one = async () => {
      while (sent < total) {
        sent++;
        const r = await fetch("/api/feed-items?scene=timeline&limit=1", { cache: "no-store" }).catch(() => null);
        if (r?.status === 429) limited++;
        else if (r?.ok) ok++;
        if (sent % 20 === 0) setStress({ sent, ok, limited, running: true });
      }
    };
    await Promise.all(Array.from({ length: 30 }, one));
    setStress({ sent, ok, limited, running: false });
  }

  if (!now) return <Empty>Reading metrics from the services…</Empty>;

  const last = history[history.length - 1] ?? { requests: 0, rejected: 0 };
  const recentRejected = history.slice(-5).reduce((a, h) => a + h.rejected, 0);
  const peak = Math.max(QUOTA * 1.2, ...history.map((h) => h.requests));
  const dt = prev ? Math.max(0.2, (now.at - prev.at) / 1000) : 1;

  const switches = [...breakerRecent.entries()]
    .map(([m, d]) => ({ ...methodInfo(m), full: m, d }))
    .filter((b) => b.d.ok + b.d.failure + b.d.rejected > 0 || b.d.rejected > 0)
    .sort((a, b) => b.d.rejected - a.d.rejected || b.d.failure - a.d.failure)
    .slice(0, 5);

  return (
    <>
      <div className="flex flex-col gap-3 rounded-2xl bg-card px-4 py-3.5">
        <div className="flex items-end gap-3.5">
          <div className="text-4xl font-extrabold leading-none tnum" style={{ color: recentRejected > 0 ? TONE.guard : "#F5F5F5" }}>
            {Math.round(recentRejected)}
          </div>
          <div className="pb-0.5 text-sm font-medium">requests turned away in the last 5 seconds</div>
        </div>
        <div className="flex h-10 items-end gap-[3px]" aria-hidden>
          {Array.from({ length: 30 }, (_, i) => history[history.length - 30 + i]).map((h, i) => {
            const total = h?.requests ?? 0;
            const rej = h?.rejected ?? 0;
            return (
              <div key={i} className="flex flex-1 flex-col justify-end overflow-hidden rounded-t-[3px] bg-line/40" style={{ height: "100%" }}>
                <div style={{ height: `${(rej / peak) * 100}%`, background: TONE.guard }} />
                <div style={{ height: `${(Math.max(0, total - rej) / peak) * 100}%`, background: TONE.sync }} />
              </div>
            );
          })}
        </div>
        <div className="text-[13px] text-muted">
          Limit: {QUOTA} requests per second per person, counted in Redis so every gateway replica agrees.{" "}
          {Math.round(last.requests)} req/s right now.
        </div>
      </div>

      <Section title="Safety switches" aside="circuit breakers, last 5 s">
        {switches.length === 0 ? (
          <Empty>No RPC calls in the last few seconds. Use the app and each backend call shows up here with its breaker state.</Empty>
        ) : (
          <div className="flex flex-col gap-3">
            {switches.map((b) => {
              const state = b.d.rejected > 0 ? "Paused" : b.d.failure > 0 ? "Struggling" : "Healthy";
              const tone = state === "Paused" ? "guard" : state === "Struggling" ? "async" : "ok";
              return (
                <Row
                  key={b.full}
                  badge={<Badge code={b.service.slice(0, 2).toUpperCase()} tone={tone} />}
                  title={<b className="font-bold">{b.name}</b>}
                  sub={
                    state === "Paused"
                      ? `${b.d.rejected} calls failed fast to protect ${b.service}`
                      : state === "Struggling"
                        ? `${b.d.failure} failures: the breaker is counting`
                        : `${b.service}.${b.method} · ${b.d.ok} calls ok`
                  }
                  right={<Pill tone={tone} solid>{state}</Pill>}
                />
              );
            })}
          </div>
        )}
      </Section>

      <Section title="How busy each service is" aside="CPU · load shedding">
        <div className="flex flex-col gap-2.5">
          {now.services.map((s) => {
            const p = prev?.services.find((x) => x.name === s.name);
            const cpu = s.cpuSeconds != null && p?.cpuSeconds != null ? ((s.cpuSeconds - p.cpuSeconds) / dt) * 100 : null;
            const shed = p ? s.shed - p.shed : 0;
            const color = !s.up ? TONE.guard : shed > 0 ? TONE.guard : cpu != null && cpu >= 70 ? TONE.async : TONE.sync;
            return (
              <div key={s.name} className="grid grid-cols-[112px_minmax(0,1fr)_78px] items-center gap-3">
                <span className="flex items-center gap-2 text-[13px] font-medium">
                  <span className="text-[10px] font-extrabold text-faint">{SERVICE_CODE[s.name] ?? ""}</span>
                  {s.name}
                </span>
                <div className="relative h-2 rounded bg-line">
                  <div className="absolute inset-y-0 left-0 rounded transition-all" style={{ width: `${Math.min(100, cpu ?? 0)}%`, background: color }} />
                </div>
                <span className="text-right text-[13px] font-bold tnum" style={{ color }}>
                  {!s.up ? "down" : shed > 0 ? `shed ${shed}` : cpu == null ? "–" : `${Math.round(cpu)}%`}
                </span>
              </div>
            );
          })}
        </div>
      </Section>

      <button
        onClick={runStress}
        disabled={stress?.running}
        className="mt-auto rounded-full bg-guard px-5 py-3.5 text-[15px] font-bold text-black disabled:opacity-70"
      >
        {stress?.running
          ? `Sending… ${stress.sent} sent, ${stress.limited} turned away`
          : stress
            ? `${stress.ok} got through, ${stress.limited} turned away. Again?`
            : "Try it: send 300 requests at once"}
      </button>
    </>
  );
}

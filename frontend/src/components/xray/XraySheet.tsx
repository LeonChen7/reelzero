"use client";

import { xray, useXray, type XrayTab } from "@/lib/xray-store";
import { CloseIcon } from "../Icons";
import { GuardsTab } from "./GuardsTab";
import { PipelinesTab } from "./PipelinesTab";
import { TraceTab } from "./TraceTab";

const TABS: { id: XrayTab; label: string; sub: string }[] = [
  { id: "trace", label: "Trace", sub: "Watching your taps travel through reelzero" },
  { id: "guards", label: "Guards", sub: "Safety systems kicking in, live" },
  { id: "pipelines", label: "Pipelines", sub: "What keeps happening after you tap" },
];

export function XraySheet() {
  const { tab } = useXray();
  const current = TABS.find((t) => t.id === tab) ?? TABS[0];
  return (
    <aside aria-label="X-ray" className="flex w-[440px] shrink-0 py-5 pr-6 max-xl:absolute max-xl:inset-y-0 max-xl:right-0 max-xl:z-40 max-xl:w-[min(440px,100vw)] max-xl:pl-3">
      <div className="flex min-w-0 flex-1 flex-col gap-4 rounded-3xl border border-line bg-panel px-5 pb-5 pt-2.5 shadow-[0_24px_64px_rgba(0,0,0,.55)]">
        <span aria-hidden className="h-1 w-9 self-center rounded bg-raised" />
        <div className="flex items-center gap-2.5">
          <div className="min-w-0 flex-1">
            <h1 className="text-xl font-extrabold tracking-[-0.02em]">X-ray</h1>
            <div className="mt-0.5 text-[13px] text-muted">{current.sub}</div>
          </div>
          <span className="flex items-center gap-1.5 rounded-full bg-sync px-2.5 py-1 text-[11px] font-bold tracking-[0.04em] text-black">
            <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-black" />
            LIVE
          </span>
          <button aria-label="Close X-ray" onClick={() => xray.toggle(false)} className="flex h-8 w-8 items-center justify-center rounded-full bg-line">
            <CloseIcon size={14} />
          </button>
        </div>
        <nav aria-label="X-ray views" className="flex gap-1 rounded-full bg-line p-[3px]">
          {TABS.map((t) => (
            <button
              key={t.id}
              aria-current={t.id === tab ? "page" : undefined}
              onClick={() => xray.setTab(t.id)}
              className={`flex-1 rounded-full py-2 text-sm ${t.id === tab ? "bg-text font-bold text-black" : "font-semibold text-muted hover:text-text"}`}
            >
              {t.label}
            </button>
          ))}
        </nav>
        <div className="no-scrollbar -mx-1 flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-1 [&>*]:shrink-0">
          {tab === "trace" && <TraceTab />}
          {tab === "guards" && <GuardsTab />}
          {tab === "pipelines" && <PipelinesTab />}
        </div>
      </div>
    </aside>
  );
}

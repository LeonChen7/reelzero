"use client";

import { useSyncExternalStore } from "react";

/** One HTTP request the app made, as seen by the X-ray mode. */
export interface RequestRecord {
  id: number;
  at: number; // epoch ms when the request started
  method: string;
  path: string; // path as sent, e.g. /videos/123/like
  label: string; // human name, e.g. "Like"
  status: number; // HTTP status
  code: number; // business code from the response envelope
  msg: string;
  ms: number; // round trip measured in the browser
  traceId: string | null; // from the traceparent response header
}

export type XrayTab = "trace" | "guards" | "pipelines";

interface State {
  enabled: boolean;
  tab: XrayTab;
  requests: RequestRecord[]; // newest first
  pinnedId: number | null; // request shown in Trace / Pipelines; null = follow the latest interesting one
}

let state: State = { enabled: false, tab: "trace", requests: [], pinnedId: null };
const listeners = new Set<() => void>();
let nextId = 1;

function set(patch: Partial<State>) {
  state = { ...state, ...patch };
  listeners.forEach((l) => l());
}

export const xray = {
  get: () => state,
  subscribe(l: () => void) {
    listeners.add(l);
    return () => listeners.delete(l);
  },
  record(r: Omit<RequestRecord, "id">) {
    const rec = { ...r, id: nextId++ };
    set({ requests: [rec, ...state.requests].slice(0, 60) });
    return rec;
  },
  toggle(on?: boolean) {
    const enabled = on ?? !state.enabled;
    set({ enabled });
    try {
      localStorage.setItem("xray", enabled ? "1" : "0");
    } catch {}
  },
  setTab(tab: XrayTab) {
    set({ tab, enabled: true });
  },
  pin(id: number | null) {
    set({ pinnedId: id });
  },
  restore() {
    try {
      if (localStorage.getItem("xray") === "1") set({ enabled: true });
    } catch {}
  },
};

export function useXray(): State {
  return useSyncExternalStore(xray.subscribe, xray.get, xray.get);
}

/** Requests worth tracing by default: user actions, not background polling or telemetry. */
export function isInteresting(r: RequestRecord) {
  return !!r.traceId && !/tracking-events|playback-qos|message-stats/.test(r.path);
}

/** The request the Trace and Pipelines tabs should show. */
export function selectedRequest(s: State): RequestRecord | undefined {
  if (s.pinnedId != null) return s.requests.find((r) => r.id === s.pinnedId);
  return s.requests.find((r) => isInteresting(r) && r.method !== "GET") ?? s.requests.find(isInteresting);
}

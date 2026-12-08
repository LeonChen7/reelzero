"use client";

import { api } from "./api";

// Batches watch activity (impressions, plays, progress, completions) and sends
// it to /tracking-events every few seconds: the input to recommendation and QoS.

interface TrackEvent {
  event_type: "impression" | "play" | "progress" | "complete";
  video_id: string;
  scene: string;
  timestamp: number;
  position?: number;
  progress?: number;
  watch_ms?: number;
  duration_ms?: number;
}

let queue: TrackEvent[] = [];
let timer: ReturnType<typeof setTimeout> | null = null;

function flush() {
  timer = null;
  if (!queue.length) return;
  const batch = queue.splice(0, 50);
  api.track(batch).catch(() => {});
  if (queue.length) schedule();
}

function schedule() {
  if (!timer) timer = setTimeout(flush, 4000);
}

export function track(e: Omit<TrackEvent, "timestamp">) {
  queue.push({ ...e, timestamp: Date.now() });
  schedule();
}

if (typeof window !== "undefined") {
  window.addEventListener("pagehide", flush);
}

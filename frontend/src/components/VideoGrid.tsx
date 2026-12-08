"use client";

import type { Video } from "@/lib/api";

// Grid of portrait thumbnails; the first frame stands in for a cover.
export function VideoGrid({ videos, empty }: { videos: Video[]; empty: string }) {
  if (!videos.length) return <div className="py-16 text-center text-muted">{empty}</div>;
  return (
    <div className="grid grid-cols-[repeat(auto-fill,minmax(160px,1fr))] gap-1">
      {videos.map((v) => (
        <a key={v.video_id} href={v.video_url} target="_blank" rel="noreferrer" className="group relative overflow-hidden rounded-md bg-card" style={{ aspectRatio: "9 / 16" }}>
          {v.cover_url ? (
            <img src={v.cover_url} alt="" className="h-full w-full object-cover" />
          ) : (
            <video src={`${v.video_url}#t=1`} muted playsInline preload="metadata" className="h-full w-full object-cover" />
          )}
          <div className="absolute inset-x-0 bottom-0 bg-gradient-to-b from-transparent to-black/70 px-2.5 pb-2 pt-6 text-[13px] font-semibold">
            {v.title || "Untitled"}
          </div>
        </a>
      ))}
    </div>
  );
}

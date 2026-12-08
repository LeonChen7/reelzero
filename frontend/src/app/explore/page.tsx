"use client";

import { useEffect, useState } from "react";
import { api, ApiError, type Video } from "@/lib/api";
import { SearchIcon } from "@/components/Icons";
import { VideoGrid } from "@/components/VideoGrid";

export default function ExplorePage() {
  const [q, setQ] = useState("");
  const [videos, setVideos] = useState<Video[]>([]);
  const [title, setTitle] = useState("Trending");
  const [err, setErr] = useState("");

  useEffect(() => {
    api
      .popular()
      .then((r) => setVideos((r.items ?? []).map((i) => i.videos)))
      .catch((e: ApiError) => setErr(e.message));
  }, []);

  async function search(e: React.FormEvent) {
    e.preventDefault();
    if (!q.trim()) return;
    setErr("");
    try {
      const r = await api.search(q.trim());
      setVideos(r.videos ?? []);
      setTitle(`Results for “${q.trim()}”`);
    } catch (e) {
      setErr((e as ApiError).message);
    }
  }

  return (
    <div className="no-scrollbar h-full overflow-y-auto px-8 py-7">
      <form onSubmit={search} className="mx-auto mb-7 flex max-w-xl items-center gap-3 rounded-full bg-card px-5">
        <SearchIcon size={20} className="text-muted" />
        <label htmlFor="q" className="sr-only">Search videos</label>
        <input id="q" value={q} onChange={(e) => setQ(e.target.value)} placeholder="Search videos" className="h-12 flex-1 bg-transparent text-[15px] outline-none placeholder:text-faint" />
      </form>
      <h1 className="mb-4 text-xl font-extrabold">{title}</h1>
      {err && <div className="mb-4 text-sm text-guard">{err}</div>}
      <VideoGrid videos={videos} empty="No videos found." />
    </div>
  );
}

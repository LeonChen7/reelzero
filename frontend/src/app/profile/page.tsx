"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense, useEffect, useState } from "react";
import { api, ApiError, type Video } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { Avatar } from "@/components/Avatar";
import { VideoGrid } from "@/components/VideoGrid";

type Tab = "videos" | "likes" | "saved";

function Profile() {
  const params = useSearchParams();
  const { me } = useAuth();
  const id = params.get("id") ?? me?.user_id ?? "";
  const isMe = !!me && id === me.user_id;
  const [tab, setTab] = useState<Tab>("videos");
  const [videos, setVideos] = useState<Video[]>([]);
  const [err, setErr] = useState("");

  useEffect(() => {
    if (!id) return;
    setErr("");
    const load =
      tab === "videos"
        ? api.userVideos(id).then((r) => r.videos ?? [])
        : tab === "likes"
          ? api.myLikes().then((r) => r.video_list ?? [])
          : api.myFavorites().then((r) => r.video_list ?? []);
    load.then(setVideos).catch((e: ApiError) => {
      setVideos([]);
      setErr(e.message);
    });
  }, [id, tab]);

  if (!id)
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 text-muted">
        Log in to see your profile.
        <Link href="/login" className="rounded-full bg-heart px-5 py-2.5 font-bold text-white">Log in</Link>
      </div>
    );

  const name = isMe ? me!.username : `user ${id.slice(-4)}`;
  const tabs: Tab[] = isMe ? ["videos", "likes", "saved"] : ["videos"];
  return (
    <div className="no-scrollbar h-full overflow-y-auto px-8 py-8">
      <div className="mx-auto max-w-4xl">
        <div className="mb-7 flex items-center gap-6">
          <Avatar name={name} url={isMe ? me!.photo_url || undefined : undefined} size={96} />
          <div>
            <h1 className="text-2xl font-extrabold">{name}</h1>
            <div className="mt-1 text-[15px] text-muted">{videos.length} {tab === "videos" ? "videos" : tab}</div>
          </div>
        </div>
        <div role="tablist" className="mb-4 flex gap-6 border-b border-line">
          {tabs.map((t) => (
            <button key={t} role="tab" aria-selected={tab === t} onClick={() => setTab(t)} className={`-mb-px border-b-2 pb-3 text-[15px] capitalize ${tab === t ? "border-text font-bold" : "border-transparent text-muted"}`}>
              {t}
            </button>
          ))}
        </div>
        {err && <div className="mb-4 text-sm text-guard">{err}</div>}
        <VideoGrid videos={videos} empty="No videos yet." />
      </div>
    </div>
  );
}

export default function ProfilePage() {
  return (
    <Suspense>
      <Profile />
    </Suspense>
  );
}

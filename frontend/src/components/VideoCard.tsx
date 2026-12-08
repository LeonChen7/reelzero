"use client";

import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { api, ApiError, type FeedItem } from "@/lib/api";
import { ago, compact, ms } from "@/lib/format";
import { track } from "@/lib/tracker";
import { useXray } from "@/lib/xray-store";
import { Avatar } from "./Avatar";
import { BookmarkIcon, CommentIcon, HeartIcon, MusicIcon, ShareIcon, VolumeIcon } from "./Icons";
import { CommentSheet } from "./CommentSheet";

interface Props {
  item: FeedItem;
  active: boolean;
  scene: string;
  position: number;
  muted: boolean;
  onToggleMute: () => void;
  following: boolean;
  onFollow: (authorId: string) => void;
  onError: (msg: string, code: number) => void;
  isSelf: boolean;
}

export function VideoCard({ item, active, scene, position, muted, onToggleMute, following, onFollow, onError, isSelf }: Props) {
  const v = item.videos;
  const ref = useRef<HTMLVideoElement>(null);
  const [liked, setLiked] = useState(item.liked);
  const [likes, setLikes] = useState(item.videos_popular?.like_count ?? 0);
  const [saved, setSaved] = useState(item.favorited);
  const [saves, setSaves] = useState(item.videos_popular?.favorite_count ?? 0);
  const [comments, setComments] = useState(item.videos_popular?.comment_count ?? 0);
  const [showComments, setShowComments] = useState(false);
  const [likeState, setLikeState] = useState<{ ms: number; code: number } | null>(null);
  const { enabled: xrayOn } = useXray();
  const watched = useRef({ start: 0, sentProgress: 0, completed: false });

  // Play the visible card, pause the rest; report impressions and plays.
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    if (active) {
      el.currentTime = 0;
      el.play().catch(() => {});
      watched.current = { start: Date.now(), sentProgress: 0, completed: false };
      track({ event_type: "impression", video_id: v.video_id, scene, position });
      track({ event_type: "play", video_id: v.video_id, scene, position });
    } else {
      el.pause();
    }
  }, [active, v.video_id, scene, position]);

  function onTimeUpdate() {
    const el = ref.current;
    if (!el || !el.duration) return;
    const pct = Math.floor((el.currentTime / el.duration) * 100);
    const w = watched.current;
    if (pct >= w.sentProgress + 25 && pct < 100) {
      w.sentProgress = pct - (pct % 25);
      track({ event_type: "progress", video_id: v.video_id, scene, progress: w.sentProgress, watch_ms: Date.now() - w.start });
    }
    if (!w.completed && el.currentTime >= el.duration - 0.3) {
      w.completed = true;
      track({ event_type: "complete", video_id: v.video_id, scene, watch_ms: Date.now() - w.start, duration_ms: Math.round(el.duration * 1000) });
    }
  }

  async function toggleLike() {
    const next = !liked;
    setLiked(next);
    setLikes((n) => n + (next ? 1 : -1));
    const t0 = performance.now();
    try {
      await (next ? api.like(v.video_id) : api.unlike(v.video_id));
      setLikeState({ ms: performance.now() - t0, code: 0 });
    } catch (e) {
      const err = e as ApiError;
      setLiked(!next);
      setLikes((n) => n - (next ? 1 : -1));
      setLikeState({ ms: performance.now() - t0, code: err.code || err.status });
      onError(err.message, err.code || err.status);
    }
  }

  async function toggleSave() {
    const next = !saved;
    setSaved(next);
    setSaves((n) => n + (next ? 1 : -1));
    try {
      await (next ? api.favorite(v.video_id) : api.unfavorite(v.video_id));
    } catch (e) {
      setSaved(!next);
      setSaves((n) => n - (next ? 1 : -1));
      onError((e as ApiError).message, (e as ApiError).code);
    }
  }

  const limited = likeState?.code === 429;

  return (
    <div className="flex h-full items-end justify-center gap-4 py-5">
      <div className="relative h-full max-h-[calc(100dvh-110px)] overflow-hidden rounded-2xl bg-card" style={{ aspectRatio: "9 / 16" }}>
        <video
          ref={ref}
          src={v.video_url}
          poster={v.cover_url || undefined}
          muted={muted}
          loop
          playsInline
          preload={active ? "auto" : "metadata"}
          onTimeUpdate={onTimeUpdate}
          onClick={(e) => (e.currentTarget.paused ? e.currentTarget.play() : e.currentTarget.pause())}
          className="h-full w-full object-cover"
        />
        <button
          aria-label={muted ? "Unmute" : "Mute"}
          onClick={onToggleMute}
          className="absolute right-3 top-3 flex h-9 w-9 items-center justify-center rounded-full bg-black/40"
        >
          <VolumeIcon size={18} muted={muted} />
        </button>
        <div className="pointer-events-none absolute inset-x-0 bottom-0 flex flex-col gap-1.5 bg-gradient-to-b from-transparent to-black/60 px-[18px] pb-5 pt-12 [text-shadow:0_1px_2px_rgba(0,0,0,.4)]">
          <Link href={`/profile?id=${v.author_id}`} className="pointer-events-auto w-fit text-[17px] font-bold">
            {item.author?.username || `user ${v.author_id.slice(-4)}`} <span className="font-normal text-[#dbdbdb]">· {ago(v.created_at)}</span>
          </Link>
          {v.title && <div className="text-[15px] font-semibold">{v.title}</div>}
          {v.description && <div className="text-[15px]">{v.description}</div>}
          <div className="flex items-center gap-1.5 text-sm">
            <MusicIcon size={14} /> original sound · {item.author?.username ?? "creator"}
          </div>
        </div>
        {showComments && (
          <CommentSheet videoId={v.video_id} onClose={() => setShowComments(false)} onPosted={() => setComments((n) => n + 1)} />
        )}
      </div>

      <div className="flex flex-col items-center gap-4 pb-3">
        <div className="relative mb-2.5">
          <Link href={`/profile?id=${v.author_id}`} aria-label="Open profile">
            <Avatar name={item.author?.username} url={item.author?.photo_url || undefined} size={48} ring />
          </Link>
          {!isSelf && !following && (
            <button
              aria-label="Follow"
              onClick={() => onFollow(v.author_id)}
              className="absolute -bottom-2.5 left-3.5 h-5 w-5 rounded-full bg-heart text-sm font-bold leading-5 text-white"
            >
              +
            </button>
          )}
        </div>
        <RailButton
          label={liked ? "Unlike" : "Like"}
          count={likes}
          onClick={toggleLike}
          className={`${liked ? "text-heart" : ""} ${xrayOn && likeState ? (limited ? "shadow-[0_0_0_3px_rgba(255,77,79,.7)]" : "pulse-ring shadow-[0_0_0_3px_rgba(61,217,235,.55)]") : ""}`}
          icon={<HeartIcon size={24} />}
          chip={
            xrayOn && likeState ? (
              <span className={`rounded-md px-1.5 py-0.5 text-[11px] font-semibold text-black tnum ${limited ? "bg-guard" : likeState.code ? "bg-async" : "bg-sync"}`}>
                {limited ? "429" : likeState.code ? String(likeState.code) : ms(likeState.ms)}
              </span>
            ) : null
          }
        />
        <RailButton label="Comments" count={comments} onClick={() => setShowComments((s) => !s)} icon={<CommentIcon size={24} />} />
        <RailButton label={saved ? "Unsave" : "Save"} count={saves} onClick={toggleSave} className={saved ? "text-async" : ""} icon={<BookmarkIcon size={22} />} />
        <RailButton
          label="Share"
          onClick={() => navigator.clipboard?.writeText(v.video_url).catch(() => {})}
          icon={<ShareIcon size={22} />}
        />
      </div>
    </div>
  );
}

function RailButton({ label, count, onClick, icon, className = "", chip }: { label: string; count?: number; onClick: () => void; icon: React.ReactNode; className?: string; chip?: React.ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-1">
      <button aria-label={label} onClick={onClick} className={`flex h-12 w-12 items-center justify-center rounded-full bg-line transition-transform active:scale-90 ${className}`}>
        {icon}
      </button>
      {count !== undefined && <span className="text-[13px] font-bold tnum">{compact(count)}</span>}
      {chip}
    </div>
  );
}

"use client";

import Link from "next/link";
import { useCallback, useEffect, useRef, useState } from "react";
import { api, ApiError, type FeedItem, type Scene } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { VideoCard } from "./VideoCard";

const SCENES: { id: Scene; label: string }[] = [
  { id: "recommend", label: "Recommended" },
  { id: "following", label: "Following" },
  { id: "hot", label: "Trending" },
  { id: "timeline", label: "Latest" },
];

export function Feed() {
  const { me } = useAuth();
  const [scene, setScene] = useState<Scene>("recommend");
  const [items, setItems] = useState<FeedItem[]>([]);
  const [cursor, setCursor] = useState("");
  const [hasMore, setHasMore] = useState(true);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [authNeeded, setAuthNeeded] = useState(false);
  const [active, setActive] = useState(0);
  const [muted, setMuted] = useState(true);
  const [following, setFollowing] = useState<Set<string>>(new Set());
  const [toast, setToast] = useState<{ msg: string; code: number } | null>(null);
  const scroller = useRef<HTMLDivElement>(null);

  const load = useCallback(
    async (reset: boolean) => {
      setLoading(true);
      setError("");
      setAuthNeeded(false);
      try {
        const r = await api.feed(scene, reset ? "" : cursor);
        const got = r.items ?? [];
        setItems((prev) => {
          const seen = new Set(reset ? [] : prev.map((i) => i.videos.video_id));
          return [...(reset ? [] : prev), ...got.filter((i) => !seen.has(i.videos.video_id))];
        });
        setCursor(r.next_cursor ?? "");
        setHasMore(!!r.has_more && got.length > 0);
      } catch (e) {
        // The gateway requires a session for every feed; signed out, that is a login prompt, not an error.
        if ((e as ApiError).code === 401) setAuthNeeded(true);
        else setError((e as ApiError).message);
      } finally {
        setLoading(false);
      }
    },
    [scene, cursor]
  );

  useEffect(() => {
    setItems([]);
    setActive(0);
    setHasMore(true);
    scroller.current?.scrollTo({ top: 0 });
    load(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [scene, me?.user_id]);

  useEffect(() => {
    if (!me) return;
    api
      .following()
      .then((r) => setFollowing(new Set((r.subscriber_list ?? []).map((u) => u.user_id))))
      .catch(() => {});
  }, [me]);

  useEffect(() => {
    if (!toast) return;
    const t = setTimeout(() => setToast(null), 2600);
    return () => clearTimeout(t);
  }, [toast]);

  function onScroll() {
    const el = scroller.current;
    if (!el) return;
    const i = Math.round(el.scrollTop / el.clientHeight);
    if (i !== active) setActive(i);
    if (hasMore && !loading && i >= items.length - 2) load(false);
  }

  async function follow(authorId: string) {
    if (!me) return setToast({ msg: "Log in to follow creators.", code: 401 });
    setFollowing((s) => new Set(s).add(authorId));
    try {
      await api.follow(authorId);
    } catch (e) {
      setFollowing((s) => {
        const n = new Set(s);
        n.delete(authorId);
        return n;
      });
      setToast({ msg: (e as ApiError).message, code: (e as ApiError).code });
    }
  }

  const needsLogin = authNeeded || (!me && (scene === "following" || scene === "recommend"));

  return (
    <div className="flex h-full flex-col items-center px-6 pt-5">
      <div role="tablist" aria-label="Feed scenes" className="flex gap-7">
        {SCENES.map((s) => (
          <button
            key={s.id}
            role="tab"
            aria-selected={scene === s.id}
            onClick={() => setScene(s.id)}
            className={`border-b-[3px] py-2 text-[17px] ${scene === s.id ? "border-text font-bold" : "border-transparent font-semibold text-muted hover:text-text"}`}
          >
            {s.label}
          </button>
        ))}
      </div>

      <div className="relative w-full flex-1 overflow-hidden">
        {toast && (
          <div role="status" className="slide-in absolute left-1/2 top-4 z-30 flex -translate-x-1/2 items-center gap-2.5 rounded-xl bg-[rgba(20,20,20,.92)] px-4 py-3 text-sm font-medium">
            <span className={`h-2 w-2 rounded-full ${toast.code === 429 ? "bg-guard" : "bg-async"}`} />
            {toast.code === 429 ? "You're tapping too fast. Try again in a moment." : toast.msg}
          </div>
        )}
        <div ref={scroller} onScroll={onScroll} className="no-scrollbar h-full snap-y snap-mandatory overflow-y-scroll">
          {items.map((it, i) => (
            <section key={it.videos.video_id} className="h-full snap-start snap-always">
              {Math.abs(i - active) <= 2 ? (
                <VideoCard
                  item={it}
                  active={i === active}
                  scene={scene}
                  position={i}
                  muted={muted}
                  onToggleMute={() => setMuted((m) => !m)}
                  following={following.has(it.videos.author_id)}
                  onFollow={follow}
                  onError={(msg, code) => setToast({ msg, code })}
                  isSelf={me?.user_id === it.videos.author_id}
                />
              ) : null}
            </section>
          ))}
          {!loading && items.length === 0 && (
            <div className="flex h-full flex-col items-center justify-center gap-3 text-center text-muted">
              {error ? (
                <>
                  <div className="text-text">Couldn&apos;t load the feed</div>
                  <div className="max-w-sm text-sm">{error}</div>
                </>
              ) : needsLogin ? (
                <>
                  <div className="text-text">Log in to see this feed</div>
                  <Link href="/login" className="rounded-full bg-heart px-5 py-2.5 font-bold text-white">
                    Log in
                  </Link>
                </>
              ) : (
                <>
                  <div className="text-text">Nothing here yet</div>
                  <div className="text-sm">Publish a video, or run <code className="font-mono">make seed</code> for demo content.</div>
                </>
              )}
            </div>
          )}
          {loading && items.length === 0 && <div className="flex h-full items-center justify-center text-muted">Loading…</div>}
        </div>
      </div>
    </div>
  );
}

"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { api, ApiError, type Message } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { ago } from "@/lib/format";
import { Avatar } from "@/components/Avatar";

export default function MessagesPage() {
  const { me } = useAuth();
  const [items, setItems] = useState<Message[] | null>(null);
  const [err, setErr] = useState("");

  useEffect(() => {
    if (!me) return;
    api
      .messages()
      .then((r) => setItems(r.items ?? []))
      .catch((e: ApiError) => setErr(e.message));
  }, [me]);

  if (!me)
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 text-muted">
        Log in to see your notifications.
        <Link href="/login" className="rounded-full bg-heart px-5 py-2.5 font-bold text-white">Log in</Link>
      </div>
    );

  return (
    <div className="no-scrollbar h-full overflow-y-auto px-8 py-7">
      <div className="mx-auto max-w-xl">
        <div className="mb-5 flex items-center justify-between">
          <h1 className="text-2xl font-extrabold">Notifications</h1>
          <button onClick={() => api.markAllRead().then(() => setItems((l) => l?.map((m) => ({ ...m, is_read: true })) ?? null)).catch(() => {})} className="text-sm font-semibold text-muted hover:text-text">
            Mark all read
          </button>
        </div>
        {err && <div className="text-sm text-guard">{err}</div>}
        {items?.length === 0 && <div className="py-16 text-center text-muted">Nothing yet. Likes, comments and follows on your videos land here.</div>}
        <div className="flex flex-col">
          {items?.map((m) => (
            <div key={m.message_id} className="flex items-center gap-3 border-b border-line py-3.5">
              <Avatar name={m.sender_nickname || m.sender_id} url={m.sender_avatar_url || undefined} size={44} />
              <div className="min-w-0 flex-1">
                <div className="text-[15px]">
                  <b className="font-bold">{m.sender_nickname || `user ${m.sender_id.slice(-4)}`}</b> {m.content || m.title}
                </div>
                <div className="text-[13px] text-muted">{ago(m.created_at)}</div>
              </div>
              {!m.is_read && <span className="h-2 w-2 rounded-full bg-heart" aria-label="unread" />}
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}

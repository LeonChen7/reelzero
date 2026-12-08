"use client";

import { useEffect, useState } from "react";
import { api, ApiError, type Comment } from "@/lib/api";
import { ago } from "@/lib/format";
import { Avatar } from "./Avatar";
import { CloseIcon } from "./Icons";

export function CommentSheet({ videoId, onClose, onPosted }: { videoId: string; onClose: () => void; onPosted: () => void }) {
  const [list, setList] = useState<Comment[] | null>(null);
  const [text, setText] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);

  const load = () =>
    api
      .comments(videoId)
      .then((r) => setList(r.comment_list ?? []))
      .catch((e: ApiError) => {
        setList([]);
        setErr(e.message);
      });
  useEffect(() => {
    load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [videoId]);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (!text.trim()) return;
    setBusy(true);
    setErr("");
    try {
      await api.comment(videoId, text.trim());
      setText("");
      onPosted();
      await load();
    } catch (e) {
      setErr((e as ApiError).message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="absolute inset-x-0 bottom-0 z-20 flex max-h-[70%] flex-col rounded-t-3xl border-t border-line bg-panel slide-in">
      <div className="flex items-center justify-between px-5 pb-2 pt-3">
        <span aria-hidden className="mx-auto h-1 w-9 rounded bg-raised" />
      </div>
      <div className="flex items-center justify-between px-5 pb-3">
        <h2 className="text-base font-bold">{list ? `${list.length} comments` : "Comments"}</h2>
        <button aria-label="Close comments" onClick={onClose} className="flex h-8 w-8 items-center justify-center rounded-full bg-line">
          <CloseIcon size={14} />
        </button>
      </div>
      <div className="no-scrollbar flex-1 space-y-4 overflow-y-auto px-5 pb-4">
        {list === null && <div className="text-sm text-muted">Loading…</div>}
        {list?.length === 0 && <div className="text-sm text-muted">No comments yet. Say something.</div>}
        {list?.map((c) => (
          <div key={c.comment_id} className="flex gap-3">
            <Avatar name={c.user_id} size={32} />
            <div className="min-w-0">
              <div className="text-[13px] text-muted">
                user {c.user_id.slice(-4)} · {ago(c.created_at)}
              </div>
              <div className="text-[15px]">{c.content}</div>
            </div>
          </div>
        ))}
      </div>
      <form onSubmit={submit} className="flex items-center gap-2 border-t border-line px-4 py-3">
        <label htmlFor="comment" className="sr-only">
          Add a comment
        </label>
        <input
          id="comment"
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder="Add a comment…"
          className="h-11 flex-1 rounded-full bg-card px-4 text-[15px] outline-none placeholder:text-faint"
        />
        <button disabled={busy || !text.trim()} className="h-11 rounded-full px-4 font-bold text-heart disabled:text-faint">
          Post
        </button>
      </form>
      {err && <div className="px-5 pb-3 text-sm text-guard">{err}</div>}
    </div>
  );
}

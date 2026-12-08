"use client";

import Link from "next/link";
import { useState } from "react";
import { api, ApiError } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { xray } from "@/lib/xray-store";

export default function PublishPage() {
  const { me } = useAuth();
  const [file, setFile] = useState<File | null>(null);
  const [title, setTitle] = useState("");
  const [desc, setDesc] = useState("");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);

  if (!me)
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 text-muted">
        Log in to publish.
        <Link href="/login" className="rounded-full bg-heart px-5 py-2.5 font-bold text-white">Log in</Link>
      </div>
    );

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (!file) return;
    setBusy(true);
    setMsg(null);
    try {
      const r = await api.publish(file, title || file.name, desc);
      setMsg({ ok: true, text: `Published (video ${r.video_id}). Open X-ray › Pipelines to watch it reach your followers.` });
      xray.setTab("pipelines");
      setFile(null);
      setTitle("");
      setDesc("");
    } catch (e) {
      setMsg({ ok: false, text: (e as ApiError).message });
    } finally {
      setBusy(false);
    }
  }

  const field = "w-full rounded-xl border border-line bg-card px-4 text-[15px] outline-none focus:border-faint";
  return (
    <div className="no-scrollbar h-full overflow-y-auto px-8 py-7">
      <form onSubmit={submit} className="mx-auto flex max-w-xl flex-col gap-4">
        <h1 className="text-2xl font-extrabold">Publish a video</h1>
        <label className="flex cursor-pointer flex-col items-center justify-center gap-2 rounded-2xl border-2 border-dashed border-line bg-card px-6 py-14 text-center hover:border-faint">
          <span className="text-[15px] font-bold">{file ? file.name : "Choose a video"}</span>
          <span className="text-[13px] text-muted">{file ? `${(file.size / 1048576).toFixed(1)} MB` : "MP4, up to 200 MB"}</span>
          <input type="file" accept="video/*" className="sr-only" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
        </label>
        <label htmlFor="t" className="sr-only">Title</label>
        <input id="t" className={`${field} h-12`} placeholder="Title" value={title} onChange={(e) => setTitle(e.target.value)} />
        <label htmlFor="d" className="sr-only">Description</label>
        <textarea id="d" className={`${field} min-h-24 py-3`} placeholder="Description, #tags" value={desc} onChange={(e) => setDesc(e.target.value)} />
        <button disabled={!file || busy} className="h-12 rounded-xl bg-heart font-bold text-white disabled:opacity-50">
          {busy ? "Uploading…" : "Post"}
        </button>
        {msg && <div className={`text-sm ${msg.ok ? "text-ok" : "text-guard"}`}>{msg.text}</div>}
      </form>
    </div>
  );
}

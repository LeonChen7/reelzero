"use client";

import { useRouter } from "next/navigation";
import { useState } from "react";
import { api, ApiError } from "@/lib/api";
import { useAuth } from "@/lib/auth";

export default function LoginPage() {
  const router = useRouter();
  const { reload } = useAuth();
  const [mode, setMode] = useState<"login" | "signup">("login");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [mfa, setMfa] = useState("");
  const [needMfa, setNeedMfa] = useState(false);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setErr("");
    setBusy(true);
    try {
      if (mode === "signup") await api.register(username, password);
      await api.login(username, password, mfa);
      await reload();
      router.push("/");
    } catch (e) {
      const ae = e as ApiError;
      if (/MFA/i.test(ae.message)) setNeedMfa(true);
      setErr(ae.message);
    } finally {
      setBusy(false);
    }
  }

  const field = "h-12 w-full rounded-xl border border-line bg-card px-4 text-[15px] outline-none focus:border-faint";
  return (
    <div className="flex h-full items-center justify-center px-6">
      <form onSubmit={submit} className="flex w-full max-w-[360px] flex-col gap-3">
        <h1 className="mb-1 text-center text-[32px] font-extrabold tracking-[-0.03em]">reelzero</h1>
        <p className="mb-3 text-center text-[15px] text-muted">{mode === "login" ? "Log in to like, follow and post." : "Create an account in seconds."}</p>
        <label className="sr-only" htmlFor="u">Username</label>
        <input id="u" className={field} placeholder="Username" autoComplete="username" value={username} onChange={(e) => setUsername(e.target.value)} />
        <label className="sr-only" htmlFor="p">Password</label>
        <input id="p" className={field} placeholder="Password" type="password" autoComplete={mode === "login" ? "current-password" : "new-password"} value={password} onChange={(e) => setPassword(e.target.value)} />
        {needMfa && (
          <>
            <label className="sr-only" htmlFor="m">Authenticator code</label>
            <input id="m" className={field} placeholder="6-digit authenticator code" inputMode="numeric" value={mfa} onChange={(e) => setMfa(e.target.value)} />
          </>
        )}
        <button disabled={busy || !username || !password} className="mt-1 h-12 rounded-xl bg-heart font-bold text-white disabled:opacity-50">
          {busy ? "…" : mode === "login" ? "Log in" : "Sign up"}
        </button>
        {err && <div className="text-center text-sm text-guard">{err}</div>}
        <button type="button" onClick={() => setMode(mode === "login" ? "signup" : "login")} className="mt-2 text-sm text-muted">
          {mode === "login" ? "No account? " : "Have an account? "}
          <span className="font-bold text-text">{mode === "login" ? "Sign up" : "Log in"}</span>
        </button>
        <p className="mt-6 text-center text-xs text-faint">Demo accounts after <code className="font-mono">make seed</code>: mika, alex, sam · password reelzero123</p>
      </form>
    </div>
  );
}

import type { ReactNode } from "react";
import type { Tone } from "@/lib/journey";

export const TONE: Record<Tone | "ok", string> = {
  sync: "#3DD9EB",
  store: "#A78BFA",
  async: "#FFB020",
  guard: "#FF4D4F",
  ok: "#3DDC97",
};

export function tint(hex: string, a: number) {
  const n = parseInt(hex.slice(1), 16);
  return `rgba(${n >> 16},${(n >> 8) & 255},${n & 255},${a})`;
}

export function Badge({ code, tone }: { code: string; tone: Tone | "ok" }) {
  const c = TONE[tone];
  return (
    <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full text-xs font-extrabold" style={{ color: c, background: tint(c, 0.16) }}>
      {code}
    </span>
  );
}

export function Pill({ children, tone, solid }: { children: ReactNode; tone?: Tone | "ok"; solid?: boolean }) {
  const c = tone ? TONE[tone] : undefined;
  return (
    <span
      className="whitespace-nowrap rounded-full px-2.5 py-1 text-xs font-bold tnum"
      style={solid && c ? { background: c, color: "#000" } : { background: "#262626", color: "#F5F5F5" }}
    >
      {children}
    </span>
  );
}

export function Row({ badge, title, sub, right }: { badge: ReactNode; title: ReactNode; sub?: ReactNode; right?: ReactNode }) {
  return (
    <div className="slide-in flex items-center gap-3">
      {badge}
      <div className="min-w-0 flex-1">
        <div className="text-sm">{title}</div>
        {sub && <div className="mt-px truncate text-xs text-muted tnum">{sub}</div>}
      </div>
      {right}
    </div>
  );
}

export function Section({ title, aside, children }: { title: string; aside?: ReactNode; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-3">
      <div className="flex items-baseline justify-between gap-3">
        <h2 className="text-[15px] font-bold">{title}</h2>
        {aside && <div className="text-xs text-muted">{aside}</div>}
      </div>
      {children}
    </section>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <div className="rounded-2xl bg-card px-4 py-3.5 text-[13px] leading-relaxed text-muted">{children}</div>;
}

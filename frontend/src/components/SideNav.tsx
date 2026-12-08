"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useEffect, useState } from "react";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { xray, useXray } from "@/lib/xray-store";
import { Avatar } from "./Avatar";
import { HomeIcon, PlusSquareIcon, SearchIcon, SendIcon } from "./Icons";

export function SideNav() {
  const path = usePathname();
  const { me } = useAuth();
  const { enabled } = useXray();
  const [unread, setUnread] = useState(0);

  useEffect(() => {
    if (!me) return;
    const load = () => api.unread().then((r) => setUnread(r.unread_count)).catch(() => {});
    load();
    const t = setInterval(load, 15000);
    return () => clearInterval(t);
  }, [me]);

  const items = [
    { href: "/", label: "Feed", icon: <HomeIcon size={26} /> },
    { href: "/explore", label: "Explore", icon: <SearchIcon size={26} /> },
    { href: "/publish", label: "Publish", icon: <PlusSquareIcon size={26} /> },
    { href: "/messages", label: "Messages", icon: <SendIcon size={26} />, badge: unread },
  ];

  return (
    <nav aria-label="Main" className="flex w-[76px] shrink-0 flex-col gap-1 border-r border-line px-3 py-7 lg:w-[240px] lg:px-4">
      <Link href="/" className="px-3 pb-6 text-[26px] font-extrabold tracking-[-0.03em]">
        <span className="hidden lg:inline">reelzero</span>
        <span className="lg:hidden">rz</span>
      </Link>
      {items.map((it) => {
        const active = it.href === "/" ? path === "/" : path.startsWith(it.href);
        return (
          <Link
            key={it.href}
            href={it.href}
            className={`flex h-12 items-center gap-4 rounded-[10px] px-3 text-base hover:bg-card ${active ? "font-bold" : "font-normal"}`}
          >
            {it.icon}
            <span className="hidden lg:inline">{it.label}</span>
            {!!it.badge && (
              <span className="ml-auto hidden h-5 min-w-5 items-center justify-center rounded-full bg-heart px-1.5 text-xs font-bold text-white lg:flex">
                {it.badge > 99 ? "99+" : it.badge}
              </span>
            )}
          </Link>
        );
      })}
      <Link
        href={me ? "/profile" : "/login"}
        className={`flex h-12 items-center gap-4 rounded-[10px] px-3 text-base hover:bg-card ${path.startsWith("/profile") || path.startsWith("/login") ? "font-bold" : ""}`}
      >
        <Avatar name={me?.username ?? "?"} url={me?.photo_url || undefined} size={26} />
        <span className="hidden lg:inline">{me ? "Profile" : "Log in"}</span>
      </Link>

      <div className="mt-auto flex flex-col items-center gap-1.5 border-t border-line px-1 pt-4 lg:flex-row lg:justify-between lg:gap-3 lg:px-3">
        <span className="text-[11px] font-bold lg:hidden">X-ray</span>
        <div className="hidden lg:block">
          <div className="text-[15px] font-bold">X-ray mode</div>
          <div className="mt-0.5 text-[13px] text-muted">See your taps travel</div>
        </div>
        <button
          role="switch"
          aria-checked={enabled}
          aria-label="X-ray mode"
          onClick={() => xray.toggle()}
          className={`relative h-[26px] w-11 shrink-0 rounded-full transition-colors ${enabled ? "bg-sync" : "bg-raised"}`}
        >
          <span className={`absolute top-[3px] h-5 w-5 rounded-full bg-white transition-all ${enabled ? "right-[3px]" : "right-[21px]"}`} />
        </button>
      </div>
    </nav>
  );
}

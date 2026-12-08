"use client";

import { useEffect, type ReactNode } from "react";
import { AuthProvider } from "@/lib/auth";
import { xray, useXray } from "@/lib/xray-store";
import { SideNav } from "./SideNav";
import { XraySheet } from "./xray/XraySheet";

export function Shell({ children }: { children: ReactNode }) {
  const { enabled } = useXray();
  useEffect(() => xray.restore(), []);
  return (
    <AuthProvider>
      <div className="flex h-dvh overflow-hidden">
        <SideNav />
        <main className="min-w-0 flex-1 overflow-hidden">{children}</main>
        {enabled && <XraySheet />}
      </div>
    </AuthProvider>
  );
}

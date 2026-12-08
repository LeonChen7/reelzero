"use client";

import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from "react";
import { api, type User } from "./api";

interface Auth {
  me: User | null;
  ready: boolean;
  reload: () => Promise<void>;
}

const Ctx = createContext<Auth>({ me: null, ready: false, reload: async () => {} });

export function AuthProvider({ children }: { children: ReactNode }) {
  const [me, setMe] = useState<User | null>(null);
  const [ready, setReady] = useState(false);
  const reload = useCallback(async () => {
    try {
      setMe((await api.me()).user);
    } catch {
      setMe(null);
    } finally {
      setReady(true);
    }
  }, []);
  useEffect(() => {
    reload();
  }, [reload]);
  return <Ctx.Provider value={{ me, ready, reload }}>{children}</Ctx.Provider>;
}

export const useAuth = () => useContext(Ctx);

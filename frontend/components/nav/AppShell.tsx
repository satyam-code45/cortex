"use client";

// AppShell owns the session: one /api/auth/me probe shared through context.

import { createContext, useContext, useEffect, useState } from "react";

import { Header } from "@/components/nav/Header";
import { getConnections } from "@/lib/api";
import { useAuth, type AuthState } from "@/lib/useAuth";

const AuthContext = createContext<AuthState>({
  me: null,
  loading: true,
  refresh: () => {},
});

// useAuthContext reads the shared session state anywhere under AppShell.
export function useAuthContext(): AuthState {
  return useContext(AuthContext);
}

export function AppShell({ children }: { children: React.ReactNode }) {
  const auth = useAuth();

  // Whether there is an indexed corpus (gates the Sources nav entry). undefined
  // until probed, so the tab never appears and then vanishes.
  const [indexingAvailable, setIndexingAvailable] = useState<boolean | undefined>(undefined);
  useEffect(() => {
    if (!auth.me) return;
    let cancelled = false;
    void getConnections()
      .then((info) => {
        if (!cancelled) setIndexingAvailable(info.indexing_available);
      })
      .catch(() => {
        // Leave it unknown on failure rather than flicker.
      });
    return () => {
      cancelled = true;
    };
  }, [auth.me]);

  return (
    <AuthContext.Provider value={auth}>
      <div className="flex h-full flex-col">
        <Header me={auth.me} indexingAvailable={indexingAvailable} />
        <div className="min-h-0 flex-1">{children}</div>
      </div>
    </AuthContext.Provider>
  );
}

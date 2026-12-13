"use client";

// useAuth loads the signed-in identity once per mount. /api/auth/me is exempt
// from global 401 routing, so this hook redirects itself.

import { isPublicPath } from "./publicPaths";
import { useCallback, useEffect, useState } from "react";

import { ApiRequestError, getMe } from "./api";
import type { Me } from "./types";

export interface AuthState {
  // null while loading or signed out.
  me: Me | null;
  loading: boolean;
  // refresh re-fetches, e.g. after the LLM key changes.
  refresh: () => void;
}

export function useAuth(): AuthState {
  const [me, setMe] = useState<Me | null>(null);
  const [loading, setLoading] = useState(true);

  const refresh = useCallback(() => {
    getMe().then(
      (identity) => {
        setMe(identity);
        setLoading(false);
      },
      (err: unknown) => {
        setMe(null);
        setLoading(false);
        if (
          err instanceof ApiRequestError &&
          err.status === 401 &&
          !isPublicPath(window.location.pathname)
        ) {
          window.location.assign("/login");
        }
      },
    );
  }, []);

  useEffect(refresh, [refresh]);

  return { me, loading, refresh };
}

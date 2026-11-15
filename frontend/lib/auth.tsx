"use client";

import { createContext, useCallback, useContext, useEffect, useMemo, useState } from "react";

import { api, clearToken, getToken, setToken, UNAUTHORIZED_EVENT } from "@/lib/api";
import type { AuthResponse, User } from "@/lib/types";

type Status = "loading" | "authed" | "anon";

interface AuthContextValue {
  status: Status;
  user: User | null;
  signIn: (email: string, password: string) => Promise<void>;
  signUp: (name: string, email: string, password: string) => Promise<void>;
  signOut: () => Promise<void>;
  /** Replace the cached user (after profile/consent updates). */
  setUser: (u: User) => void;
  /** Store a freshly issued token (e.g. after a password change). */
  adoptAuth: (r: AuthResponse) => void;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const [status, setStatus] = useState<Status>("loading");
  const [user, setUserState] = useState<User | null>(null);

  const adoptAuth = useCallback((r: AuthResponse) => {
    setToken(r.token);
    setUserState(r.user);
    setStatus("authed");
  }, []);

  // Restore the session from a stored token.
  useEffect(() => {
    const ctrl = new AbortController();
    const restore = async () => {
      if (!getToken()) {
        setStatus("anon");
        return;
      }
      try {
        const u = await api<User>("/me", { signal: ctrl.signal });
        setUserState(u);
        setStatus("authed");
      } catch (err) {
        if ((err as Error).name === "AbortError") return;
        // A 401 already cleared the token; for network errors keep the token but treat as anon.
        setUserState(null);
        setStatus("anon");
      }
    };
    void restore();
    return () => ctrl.abort();
  }, []);

  // Any 401 from the API signs the user out everywhere in the UI.
  useEffect(() => {
    const onUnauthorized = () => {
      setUserState(null);
      setStatus("anon");
    };
    window.addEventListener(UNAUTHORIZED_EVENT, onUnauthorized);
    return () => window.removeEventListener(UNAUTHORIZED_EVENT, onUnauthorized);
  }, []);

  const signIn = useCallback(
    async (email: string, password: string) => {
      adoptAuth(await api<AuthResponse>("/auth/signin", { method: "POST", body: { email, password }, auth: false }));
    },
    [adoptAuth],
  );

  const signUp = useCallback(
    async (name: string, email: string, password: string) => {
      adoptAuth(
        await api<AuthResponse>("/auth/signup", { method: "POST", body: { name, email, password }, auth: false }),
      );
    },
    [adoptAuth],
  );

  const signOut = useCallback(async () => {
    try {
      // Revokes the token on every device (bumps token_version).
      await api<void>("/auth/logout", { method: "POST" });
    } catch {
      /* clear locally regardless */
    }
    clearToken();
    setUserState(null);
    setStatus("anon");
  }, []);

  const value = useMemo<AuthContextValue>(
    () => ({ status, user, signIn, signUp, signOut, setUser: setUserState, adoptAuth }),
    [status, user, signIn, signUp, signOut, adoptAuth],
  );
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error("useAuth must be used inside <AuthProvider>");
  return ctx;
}

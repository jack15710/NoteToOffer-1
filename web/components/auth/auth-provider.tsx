"use client";

import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  AUTH_EVENT,
  clearAuth,
  getStoredAccount,
  getTokens,
  mergeAccount,
  setStoredAccount,
  setTokens,
} from "@/lib/auth-store";
import { ApiError, fetchMe, login, logout, register } from "@/lib/api";
import type { Account, AuthResult } from "@/lib/types";

interface AuthContextValue {
  account: Account | null;
  loading: boolean;
  signIn: (input: { email: string; password: string; cfToken?: string }) => Promise<Account>;
  signUp: (input: {
    email: string;
    code: string;
    username: string;
    password: string;
    cfToken?: string;
  }) => Promise<Account>;
  signOut: () => Promise<void>;
  refreshAccount: () => Promise<Account | null>;
  acceptAccount: (account: Account) => void;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [account, setAccount] = useState<Account | null>(null);
  const [loading, setLoading] = useState(true);
  const authVersionRef = useRef(0);

  const acceptAccount = useCallback((next: Account) => {
    authVersionRef.current += 1;
    setAccount(next);
    setStoredAccount(next);
  }, []);

  const acceptAuth = useCallback(
    (result: AuthResult) => {
      setTokens(result.tokens);
      acceptAccount(result.account);
      return result.account;
    },
    [acceptAccount],
  );

  useEffect(() => {
    let alive = true;

    const onAuthEvent = (event: Event) => {
      const detail = (event as CustomEvent<{ type: string }>).detail;
      if (!alive) return;
      if (detail?.type === "logout") {
        setAccount(null);
        setLoading(false);
      } else if (detail?.type === "account") {
        setAccount(getStoredAccount());
      }
    };

    window.addEventListener(AUTH_EVENT, onAuthEvent);

    const bootstrap = async () => {
      if (!getTokens()) {
        if (alive) setLoading(false);
        return;
      }
      const versionAtStart = authVersionRef.current;
      try {
        const serverAccount = await fetchMe();
        // A sign-in may have completed while this request was in flight.
        if (!alive || authVersionRef.current !== versionAtStart) return;
        const merged = mergeAccount(serverAccount, getStoredAccount());
        setAccount(merged);
        setStoredAccount(merged);
      } catch (error) {
        if (!alive || authVersionRef.current !== versionAtStart) return;
        const stored = getStoredAccount();
        if (error instanceof ApiError && error.status === 401) {
          clearAuth();
          setAccount(null);
        } else if (stored) {
          // A cold start / network timeout must not sign the user out.
          setAccount(stored);
        } else {
          setAccount(null);
        }
      } finally {
        if (alive) setLoading(false);
      }
    };

    void bootstrap();

    return () => {
      alive = false;
      window.removeEventListener(AUTH_EVENT, onAuthEvent);
    };
  }, []);

  const signIn = useCallback(
    async (input: { email: string; password: string; cfToken?: string }) => {
      const result = await login(input);
      return acceptAuth(result);
    },
    [acceptAuth],
  );

  const signUp = useCallback(
    async (input: {
      email: string;
      code: string;
      username: string;
      password: string;
      cfToken?: string;
    }) => {
      const result = await register(input);
      return acceptAuth(result);
    },
    [acceptAuth],
  );

  const signOut = useCallback(async () => {
    await logout();
    clearAuth();
    setAccount(null);
  }, []);

  const refreshAccount = useCallback(async () => {
    try {
      const serverAccount = await fetchMe();
      const merged = mergeAccount(serverAccount, getStoredAccount());
      acceptAccount(merged);
      return merged;
    } catch {
      return null;
    }
  }, [acceptAccount]);

  const value = useMemo<AuthContextValue>(
    () => ({ account, loading, signIn, signUp, signOut, refreshAccount, acceptAccount }),
    [account, loading, signIn, signUp, signOut, refreshAccount, acceptAccount],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const context = useContext(AuthContext);
  if (!context) throw new Error("useAuth must be used inside AuthProvider");
  return context;
}

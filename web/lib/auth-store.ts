import type { Account, AuthTokens } from "./types";

const TOKENS_KEY = "nto.tokens.v1";
const ACCOUNT_KEY = "nto.account.v1";
export const AUTH_EVENT = "nto:auth";

type AuthEventDetail = { type: "tokens" | "account" | "logout" };

function canUseStorage(): boolean {
  return typeof window !== "undefined" && typeof window.localStorage !== "undefined";
}

function readJson<T>(key: string): T | null {
  if (!canUseStorage()) return null;
  try {
    const raw = window.localStorage.getItem(key);
    return raw ? (JSON.parse(raw) as T) : null;
  } catch {
    return null;
  }
}

function writeJson(key: string, value: unknown): void {
  if (!canUseStorage()) return;
  try {
    window.localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // Storage can be unavailable in private mode. The in-memory state still works
    // for the current page, so fail silently.
  }
}

function remove(key: string): void {
  if (!canUseStorage()) return;
  try {
    window.localStorage.removeItem(key);
  } catch {
    // ignore
  }
}

export function emitAuthEvent(type: AuthEventDetail["type"]): void {
  if (typeof window === "undefined") return;
  window.dispatchEvent(new CustomEvent<AuthEventDetail>(AUTH_EVENT, { detail: { type } }));
}

export function getTokens(): AuthTokens | null {
  const tokens = readJson<AuthTokens>(TOKENS_KEY);
  if (!tokens?.access_token || !tokens?.refresh_token) return null;
  return tokens;
}

export function setTokens(tokens: AuthTokens): void {
  writeJson(TOKENS_KEY, tokens);
  emitAuthEvent("tokens");
}

export function clearTokens(): void {
  remove(TOKENS_KEY);
  emitAuthEvent("logout");
}

export function getAccessToken(): string | null {
  return getTokens()?.access_token ?? null;
}

export function getRefreshToken(): string | null {
  return getTokens()?.refresh_token ?? null;
}

export function getStoredAccount(): Account | null {
  return readJson<Account>(ACCOUNT_KEY);
}

export function setStoredAccount(account: Account): void {
  writeJson(ACCOUNT_KEY, account);
  emitAuthEvent("account");
}

export function clearStoredAccount(): void {
  remove(ACCOUNT_KEY);
}

export function clearAuth(): void {
  remove(TOKENS_KEY);
  remove(ACCOUNT_KEY);
  emitAuthEvent("logout");
}

/**
 * `/api/auth/me` currently returns an account view that omits username and
 * email_verified_at (server bug in the r129 build). Prefer real values, but
 * fill gaps from the account returned at register/login time so the UI doesn't
 * claim a verified account is unverified.
 */
export function mergeAccount(server: Account, cached: Account | null): Account {
  if (!cached || cached.id !== server.id) return server;
  return {
    ...cached,
    ...server,
    username: server.username || cached.username,
    display_name: server.display_name || cached.display_name,
    email_verified_at: server.email_verified_at || cached.email_verified_at,
    email_verified: server.email_verified_at || cached.email_verified_at ? true : server.email_verified,
    needs_verification:
      Boolean(server.email_verified_at || cached.email_verified_at) ? false : server.needs_verification,
  };
}

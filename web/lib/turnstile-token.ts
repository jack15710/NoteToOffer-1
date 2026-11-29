/** Read the token Cloudflare writes to its hidden input as a fallback. */
export function currentTurnstileToken(fallback: string): string {
  if (fallback) return fallback;
  if (typeof document === "undefined") return "";
  const input = document.querySelector<HTMLInputElement>('input[name="cf-turnstile-response"]');
  return input?.value?.trim() || "";
}

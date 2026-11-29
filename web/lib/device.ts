const DEVICE_KEY = "nto.device_id";

function randomHex(bytes = 16): string {
  if (typeof crypto !== "undefined" && typeof crypto.getRandomValues === "function") {
    const array = new Uint8Array(bytes);
    crypto.getRandomValues(array);
    return Array.from(array, (b) => b.toString(16).padStart(2, "0")).join("");
  }
  let out = "";
  for (let i = 0; i < bytes * 2; i += 1) out += Math.floor(Math.random() * 16).toString(16);
  return out;
}

/** Stable per-browser device id (32 hex chars), used for refresh + device accounts. */
export function getDeviceId(): string {
  if (typeof window === "undefined") return "";
  try {
    const existing = window.localStorage.getItem(DEVICE_KEY);
    if (existing && /^[a-f0-9]{32}$/i.test(existing)) return existing.toLowerCase();
    const created = randomHex(16);
    window.localStorage.setItem(DEVICE_KEY, created);
    return created;
  } catch {
    return randomHex(16);
  }
}

let activeApiRequests = 0;
const apiActivityListeners = new Set<() => void>();

export function beginApiActivity(): void {
  activeApiRequests += 1;
  for (const listener of apiActivityListeners) listener();
}

export function endApiActivity(): void {
  activeApiRequests = Math.max(0, activeApiRequests - 1);
  for (const listener of apiActivityListeners) listener();
}

export function subscribeApiActivity(listener: () => void): () => void {
  apiActivityListeners.add(listener);
  return () => apiActivityListeners.delete(listener);
}

export function getApiActivitySnapshot(): number {
  return activeApiRequests;
}

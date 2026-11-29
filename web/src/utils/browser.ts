import { RECENT_SERVERS_KEY, RECENT_SERVERS_LIMIT } from "./constants";
import { parseServerAddress } from "./urls";

export function loadRecentServers(): string[] {
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(RECENT_SERVERS_KEY) ?? "[]");
    if (!Array.isArray(saved)) return [];
    return saved
      .filter((address): address is string => {
        if (typeof address !== "string") return false;
        try {
          return parseServerAddress(address).origin === address;
        } catch {
          return false;
        }
      })
      .slice(0, RECENT_SERVERS_LIMIT);
  } catch {
    return [];
  }
}

export function rememberRecentServer(origin: string, recent: readonly string[]) {
  const next = [origin, ...recent.filter((saved) => saved !== origin)].slice(0, RECENT_SERVERS_LIMIT);
  try {
    localStorage.setItem(RECENT_SERVERS_KEY, JSON.stringify(next));
  } catch {
    // Recent servers can still be used for the current session.
  }
  return next;
}

export function downloadBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob);
  const download = document.createElement("a");
  download.href = url;
  download.download = filename;
  download.click();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

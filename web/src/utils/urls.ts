import { DRIVES_API, LOCAL_DASHBOARD_ORIGIN, ROUTES } from "./constants";

export function parseServerAddress(value: string) {
  const url = new URL(value);
  const loopback = ["localhost", "127.0.0.1", "[::1]"].includes(url.hostname);
  if ((url.protocol !== "https:" && !(loopback && url.protocol === "http:")) || url.username || url.password) {
    throw new Error("Invalid server address");
  }
  return url;
}

export function driveURL(drive: string, action: string) {
  return `${DRIVES_API}/${encodeURIComponent(drive)}/${action}`;
}

export function inviteURL(origin: string, drive: string, token: string) {
  const url = new URL(`${ROUTES.invite}/${encodeURIComponent(drive)}`, origin);
  url.hash = new URLSearchParams({ token }).toString();
  return url.href;
}

const localDashboardKey = "freesync.local-dashboard-origin";

export function rememberLocalDashboard(callback: URL) {
  try {
    sessionStorage.setItem(localDashboardKey, callback.origin);
  } catch {
    // The default loopback address also works with browser storage disabled.
  }
}

export function localDashboardURL(path: string) {
  try {
    const origin = new URL(sessionStorage.getItem(localDashboardKey) ?? LOCAL_DASHBOARD_ORIGIN);
    if (origin.protocol === "http:" && origin.hostname === "127.0.0.1" && !origin.username && !origin.password) {
      return new URL(path, origin.origin);
    }
  } catch {
    // Ignore inaccessible or invalid browser storage.
  }
  return new URL(path, LOCAL_DASHBOARD_ORIGIN);
}

export function localMountURL(server: string, drive: string, writable: boolean) {
  const url = localDashboardURL(ROUTES.mountDrive);
  url.search = new URLSearchParams({ server, drive, write: String(writable) }).toString();
  return url.href;
}

export function storageFilesURL(connection: string) {
  return ROUTES.storageFiles.replace(":connection", encodeURIComponent(connection));
}

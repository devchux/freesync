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

export function localMountURL(server: string, drive: string) {
  const url = new URL(ROUTES.mountDrive, LOCAL_DASHBOARD_ORIGIN);
  url.search = new URLSearchParams({ server, drive }).toString();
  return url.href;
}

export function storageFilesURL(connection: string) {
  return ROUTES.storageFiles.replace(":connection", encodeURIComponent(connection));
}

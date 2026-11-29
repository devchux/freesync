import { isAxiosError } from "axios";
import { api } from "@/lib/axios";

import { DIRECT_API, LOCAL_API, type Provider } from "@/utils/constants";
import type { MountStatus, SavedConnection } from "../types";
type Settings = { provider: Provider } & Record<string, unknown>;
type ConnectionInput = { settings: Settings; passphrase: string };

export async function stopMount() {
  await api.delete(`${LOCAL_API}/mount`);
}

export async function loadMountStatus(
  signal: AbortSignal,
): Promise<MountStatus> {
  const { data } = await api.get<MountStatus>(`${LOCAL_API}/mount`, { signal });
  return data;
}

async function submitSettings<T>(
  action: "connections" | "mount",
  connection:
    | (ConnectionInput & { name: string })
    | { connectionId: string; passphrase: string; writable: boolean },
) {
  try {
    const { data } = await api.post<T>(`${DIRECT_API}/${action}`, connection);
    return data;
  } catch (error) {
    const status = isAxiosError(error) ? error.response?.status : undefined;
    if (status === 409)
      throw new Error(
        action === "connections"
          ? "That name is already in use. Choose another name."
          : "A drive is already mounted or starting.",
      );
    if (status === 404)
      throw new Error(
        "This connection is no longer available. Reload your connections.",
      );
    if (status === 422) {
      const message = isAxiosError<{ message?: string }>(error)
        ? error.response?.data?.message
        : undefined;
      throw new Error(
        message || "Couldn’t connect. Check the provider settings and credentials, then try again.",
      );
    }
    if (status === 400)
      throw new Error(
        action === "connections"
          ? "Check the name and provider settings. Use a name other than Default connection."
          : "Check the SSH key and passphrase, or try mounting read-only.",
      );
    if (status === 501)
      throw new Error(
        "Install a mount-enabled FreeSync build to mount from the dashboard.",
      );
    throw new Error("Couldn’t complete the request. Try again.");
  }
}

export async function loadConnections(signal: AbortSignal) {
  const { data } = await api.get<SavedConnection[]>(`${DIRECT_API}/connections`, {
    signal,
  });
  return data;
}

export function saveConnection(connection: ConnectionInput & { name: string }) {
  return submitSettings<void>("connections", connection);
}

export function mountStorage(connection: {
  connectionId: string;
  passphrase: string;
  writable: boolean;
}) {
  return submitSettings<void>("mount", connection);
}

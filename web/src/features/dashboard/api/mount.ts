import { api } from "@/lib/axios";
import { LOCAL_API } from "@/utils/constants";
import type { MountStatus } from "../types";

export async function stopMount() {
  await api.delete(`${LOCAL_API}/mount`);
}

export async function loadMountStatus(
  signal: AbortSignal,
): Promise<MountStatus> {
  const { data } = await api.get<MountStatus>(`${LOCAL_API}/mount`, { signal });
  return data;
}

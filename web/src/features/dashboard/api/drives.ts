import { api } from "@/lib/axios";
import type { ManagedDrivesState } from "../types";

type Drive = {
  id: string;
  owner: boolean;
  pending: boolean;
  writable: boolean;
};

export async function loadManagedDrives(signal: AbortSignal): Promise<ManagedDrivesState> {
  const { data: drives, status } = await api.get<Drive[]>("/drives", {
    signal,
    validateStatus: (status) => status === 200 || status === 401,
  });
  if (status === 401) return { state: "signed-out" };
  return {
    state: "ready",
    rows: drives.map(({ id, owner, pending, writable }) => ({
      name: id,
      access: owner ? "Owner" : writable ? "Read and write" : "Read only",
      status: pending ? "Invitation pending" : "Available",
    })),
  };
}

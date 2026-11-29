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
      owner,
      pending,
      access: owner ? "Owner" : writable ? "Read and write" : "Read only",
      status: pending ? "Invitation pending" : "Available",
    })),
  };
}

export function driveURL(drive: string, action: string) {
  return `/drives/${encodeURIComponent(drive)}/${action}`;
}

export async function updateDrive(drive: string, action: "create" | "invite" | "accept" | "revoke", params?: { email: string; write?: boolean }) {
  await api.post(driveURL(drive, action), undefined, { params });
}

export type DriveMember = { id: string; email: string; fullName: string; pending: boolean; writable: boolean };

export async function loadMembers(drive: string, signal: AbortSignal) {
  const { data } = await api.get<DriveMember[] | null>(driveURL(drive, "members"), { signal });
  return data ?? [];
}

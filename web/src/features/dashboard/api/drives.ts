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

export type DriveInviteLink = { email: string; writable: boolean };

export async function loadInviteLinks(drive: string, signal: AbortSignal) {
  const { data } = await api.get<DriveInviteLink[]>(driveURL(drive, "invite-links"), { signal });
  return data;
}

export async function createInviteLink(drive: string, email: string, write: boolean) {
  const { data } = await api.post<{ token: string }>(driveURL(drive, "invite-links"), undefined, { params: { email, write } });
  const url = new URL(`/invite/${encodeURIComponent(drive)}`, window.location.origin);
  url.hash = new URLSearchParams({ token: data.token }).toString();
  return url.href;
}

export async function revokeInviteLink(drive: string, email: string) {
  await api.delete(driveURL(drive, "invite-links"), { params: { email } });
}

export async function claimInviteLink(drive: string, token: string) {
  await api.post(driveURL(drive, "claim-invite"), { token });
}

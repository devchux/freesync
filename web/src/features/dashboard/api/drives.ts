import { DRIVES_API } from "@/utils/constants";
import { driveURL, inviteURL } from "@/utils/urls";
import { api } from "@/lib/axios";
import type { ManagedDrivesState } from "../types";

type Drive = {
  id: string;
  owner: boolean;
  pending: boolean;
  writable: boolean;
};

export async function loadManagedDrives(signal: AbortSignal): Promise<ManagedDrivesState> {
  const { data: drives, status } = await api.get<Drive[]>(DRIVES_API, {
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
  return inviteURL(window.location.origin, drive, data.token);
}

export async function revokeInviteLink(drive: string, email: string) {
  await api.delete(driveURL(drive, "invite-links"), { params: { email } });
}

export async function claimInviteLink(drive: string, token: string) {
  await api.post(driveURL(drive, "claim-invite"), { token });
}

export type ManagedObject = { Key: string; Size: number; Created?: string; LastModified?: string };
type ManagedDirectoryPage = { Objects: ManagedObject[]; Next: string };

export async function loadManagedInventory(drive: string, signal: AbortSignal, prefix?: string) {
  const { data } = await api.get<ManagedObject[] | null>(driveURL(drive, "list"), { signal, params: { prefix } });
  return data ?? [];
}

export function managedItem(drive: string, object: ManagedObject) {
  const directory = object.Key.endsWith("/");
  const path = object.Key.replace(/\/$/, "");
  return {
    path,
    storage: drive,
    entry: {
      name: path.split("/").at(-1) ?? path,
      directory,
      size: object.Size,
      created: object.Created,
      modified: object.LastModified?.startsWith("0001-") ? undefined : object.LastModified,
    },
  };
}

export async function loadManagedDirectory(drive: string, folder: string, after: string, signal: AbortSignal) {
  const prefix = folder ? `${folder}/` : "";
  const { data } = await api.get<ManagedDirectoryPage>(driveURL(drive, "list-directory"), {
    params: { prefix, after },
    signal,
  });
  return data;
}

import type { Provider } from "@/features/dashboard/lib/storage-providers";

export type Mode = "direct" | "managed"
export type Row = { name: string; access: string; status: string; owner: boolean; pending: boolean }
export type ManagedDrivesState =
  | { state: "loading" | "error" | "signed-out" }
  | { state: "ready"; rows: Row[] }

export type MountStatus = {
  state: "idle" | "starting" | "mounted" | "stopping" | "error";
  connectionId?: string;
  location?: string;
  writable: boolean;
  supported: boolean;
  sync?: "pending" | "uploading" | "synced" | "needs attention";
  platform?: string;
};

export type SavedConnection = { id: string; name: string; provider: Provider };

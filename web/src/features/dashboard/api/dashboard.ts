import { api } from "@/lib/axios"
import type { Inventory, Mode } from "../types"

type Drive = { id: string; owner: boolean; pending: boolean; writable: boolean }

export async function loadMode(signal: AbortSignal): Promise<Mode> {
  const { data: { mode } } = await api.get<{ mode: unknown }>("/api/dashboard", { signal })
  if (mode !== "direct" && mode !== "managed") throw new Error("Unknown dashboard mode")
  return mode
}

const providerNames: Record<string, string> = {
  s3: "Amazon S3", "azure-blob": "Azure Blob Storage", sftp: "SFTP", cloudinary: "Cloudinary",
}

export async function loadInventory(mode: Mode, signal: AbortSignal): Promise<Inventory> {
  if (mode === "direct") {
    const { data: { provider } } = await api.get<{ provider: string }>("/api/dashboard/provider", { signal })
    const rows = provider ? [{ name: providerNames[provider] ?? provider, access: "Local", status: "Configured" }] : []
    return { state: "ready", rows }
  }
  const { data: drives, status } = await api.get<Drive[]>("/drives", {
    signal,
    validateStatus: (status) => status === 200 || status === 401,
  })
  if (status === 401) return { state: "signed-out" }
  return {
    state: "ready",
    rows: drives.map(({ id, owner, pending, writable }) => ({
      name: id,
      access: owner ? "Owner" : writable ? "Read and write" : "Read only",
      status: pending ? "Invitation pending" : "Available",
    })),
  }
}

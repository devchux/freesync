import type { Inventory, Mode } from "../types"

type Drive = { id: string; owner: boolean; pending: boolean; writable: boolean }

export async function loadMode(signal: AbortSignal): Promise<Mode> {
  const response = await fetch("/api/dashboard", { signal })
  if (!response.ok) throw new Error("Dashboard request failed")
  const { mode } = await response.json()
  if (mode !== "direct" && mode !== "managed") throw new Error("Unknown dashboard mode")
  return mode
}

const providerNames: Record<string, string> = {
  s3: "Amazon S3", "azure-blob": "Azure Blob Storage", sftp: "SFTP", cloudinary: "Cloudinary",
}

export async function loadInventory(mode: Mode, signal: AbortSignal): Promise<Inventory> {
  const response = await fetch(mode === "direct" ? "/api/dashboard/provider" : "/drives", { signal })
  if (mode === "managed" && response.status === 401) return { state: "signed-out" }
  if (!response.ok) throw new Error("Inventory request failed")
  if (mode === "direct") {
    const { provider }: { provider: string } = await response.json()
    const rows = provider ? [{ name: providerNames[provider] ?? provider, access: "Local", status: "Configured" }] : []
    return { state: "ready", rows }
  }
  const drives: Drive[] = await response.json()
  return {
    state: "ready",
    rows: drives.map(({ id, owner, pending, writable }) => ({
      name: id,
      access: owner ? "Owner" : writable ? "Read and write" : "Read only",
      status: pending ? "Invitation pending" : "Available",
    })),
  }
}

import { isAxiosError } from "axios"
import { api } from "@/lib/axios"

export type Provider = "s3" | "azure-blob" | "sftp" | "cloudinary"
type Settings = { provider: Provider } & Record<string, unknown>
type Connection = { settings: Settings; passphrase: string }

export type MountStatus = {
  state: "idle" | "starting" | "mounted" | "error"
  location?: string
  writable: boolean
  supported: boolean
}

export async function loadMountStatus(signal: AbortSignal): Promise<MountStatus> {
  const { data } = await api.get<MountStatus>("/api/dashboard/mount", { signal })
  return data
}

async function submitSettings<T>(action: "test" | "mount", connection: Connection & { writable?: boolean }) {
  try {
    const { data } = await api.post<T>(`/api/dashboard/${action}`, connection)
    return data
  } catch (error) {
    const status = isAxiosError(error) ? error.response?.status : undefined
    if (status === 409) throw new Error("A drive is already mounted or starting.")
    if (status === 422) throw new Error("Couldn’t connect. Check the provider settings and credentials, then try again.")
    if (status === 400) throw new Error("Check the settings. For SFTP, check the private key, passphrase, and known hosts file.")
    if (status === 501) throw new Error("Install a mount-enabled FreeSync build to mount from the dashboard.")
    throw new Error("Couldn’t complete the request. Try again.")
  }
}

export function testConnection(connection: Connection) {
  return submitSettings<{ writable: boolean }>("test", connection)
}

export function mountStorage(connection: Connection & { writable: boolean }) {
  return submitSettings<void>("mount", connection)
}

import { api } from "@/lib/axios";
import { DIRECT_API } from "@/utils/constants";
import type { FileEntry, Selection } from "../lib/files";

export async function browseConnection(connectionId: string, folder: string, passphrase?: string, signal?: AbortSignal) {
  const { data } = await api.post<FileEntry[]>(
    `${DIRECT_API}/browse`,
    { connectionId, folder, passphrase: passphrase ?? "" },
    { signal },
  );
  return data;
}

export function deleteConnectionItem(target: Selection, connectionId: string, passphrase?: string) {
  return api.delete(`${DIRECT_API}/files`, {
    data: {
      connectionId,
      passphrase: passphrase ?? "",
      path: target.path,
      directory: target.entry.directory,
    },
  });
}

export function createFileTransfer(target: Selection, connectionId: string, passphrase: string | undefined, preview: boolean, signal: AbortSignal) {
  return api.post<{ url: string }>(`${DIRECT_API}/files/transfer`, {
    connectionId,
    passphrase: passphrase ?? "",
    path: target.path,
    directory: target.entry.directory,
    preview,
  }, { signal });
}

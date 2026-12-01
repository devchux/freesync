import { FileUp, Files, FolderOpen, FolderPlus, FolderUp, Upload, X } from "lucide-react";
import { isAxiosError } from "axios";
import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { useDropzone } from "react-dropzone";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { api } from "@/lib/axios";
import { DIRECT_API } from "@/utils/constants";
import { apiErrorMessage } from "@/utils/errors";
import type { FileEntry } from "@/features/dashboard/lib/files";
import type { SavedConnection } from "../types";

export const storageActions = [
  { mode: "create", label: "New folder", icon: FolderPlus },
  { mode: "files", label: "File upload", icon: FileUp },
  { mode: "directory", label: "Folder upload", icon: FolderUp },
] as const;

export type StorageAction = (typeof storageActions)[number]["mode"];
type SelectedFile = { file: File; path: string };

export function AddStorageItems({
  connection,
  folder,
  passphrase,
  onAdded,
}: {
  connection: SavedConnection;
  folder: string;
  passphrase?: string;
  onAdded: () => Promise<unknown>;
}) {
  const [mode, setMode] = useState<StorageAction>();
  return (
    <div className="flex flex-wrap gap-2">
      {storageActions.map(({ mode, label, icon: Icon }) => (
        <Button key={mode} type="button" variant="outline" aria-haspopup="dialog" onClick={() => setMode(mode)}>
          <Icon aria-hidden="true" data-icon="inline-start" />
          {label}
        </Button>
      ))}
      {mode && (
        <StorageItemsDialog
          mode={mode}
          connection={connection}
          folder={folder}
          passphrase={passphrase}
          onAdded={onAdded}
          onClose={() => setMode(undefined)}
        />
      )}
    </div>
  );
}

export function StorageItemsDialog({
  mode,
  connection,
  folder = "",
  passphrase,
  onAdded,
  onClose,
}: {
  mode: StorageAction;
  connection: SavedConnection;
  folder?: string;
  passphrase?: string;
  onAdded: () => void | Promise<unknown>;
  onClose: () => void;
}) {
  const titleId = useId();
  const nameId = useId();
  const passphraseId = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const [selection, setSelection] = useState<SelectedFile[]>([]);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");
  const title = storageActions.find((action) => action.mode === mode)?.label;
  const directory = mode === "directory";

  useEffect(() => {
    const element = dialog.current;
    element?.showModal();
    return () => element?.close();
  }, []);

  const { getRootProps, getInputProps, isDragActive, open } = useDropzone({
    disabled: pending,
    useFsAccessApi: false,
    noClick: true,
    noKeyboard: true,
    onDrop: (files, rejected) => {
      setError("");
      setStatus("");
      const next = files.map((file: File & { path?: string }) => ({
        file,
        path: directory ? (file.webkitRelativePath || file.path || "").replace(/^\/?(?:\.\/)?/, "") : file.name,
      }));
      if (rejected.length || !next.length || (directory && next.some(({ path }) => {
        const parts = path.split("/");
        return parts.length < 2 || parts.some((part) => !part || part === "." || part === ".." || part.includes("\\"));
      }))) {
        setSelection([]);
        setError(directory ? "Choose a folder containing files." : "Choose one or more files.");
        return;
      }
      setSelection(next);
    },
  });

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const values = new FormData(event.currentTarget);
    const destination = {
      connectionId: connection.id,
      passphrase: passphrase ?? String(values.get("passphrase") ?? ""),
    };
    setPending(true);
    setError("");
    setStatus("");
    let changed = false;
    const createdFolders = new Set<string>();

    async function ensureFolder(parent: string, name: string) {
      const path = [parent, name].filter(Boolean).join("/");
      if (createdFolders.has(path)) return path;
      try {
        await api.post(`${DIRECT_API}/folders`, { ...destination, folder: parent, name });
        changed = true;
      } catch (cause) {
        if (!isAxiosError(cause) || cause.response?.status !== 409) throw cause;
        const { data } = await api.post<FileEntry[]>(`${DIRECT_API}/browse`, { ...destination, folder: parent });
        if (!data.some((entry) => entry.directory && entry.name === name)) throw cause;
      }
      createdFolders.add(path);
      return path;
    }

    try {
      if (mode === "create") {
        await api.post(`${DIRECT_API}/folders`, { ...destination, folder, name: values.get("name") });
        changed = true;
      } else {
        const failures: string[] = [];
        const remaining: SelectedFile[] = [];
        for (const item of selection) {
          try {
            let target = folder;
            if (directory) {
              for (const segment of item.path.split("/").slice(0, -1)) {
                target = await ensureFolder(target, segment);
              }
            }
            const body = new FormData();
            body.append("connectionId", destination.connectionId);
            body.append("passphrase", destination.passphrase);
            body.append("folder", target);
            body.append("file", item.file);
            await api.post(`${DIRECT_API}/files`, body);
            changed = true;
          } catch (cause) {
            remaining.push(item);
            failures.push(`${item.path} — ${apiErrorMessage(cause, "Upload failed.")}`);
          }
        }
        setSelection(remaining);
        if (failures.length) {
          const uploaded = selection.length - remaining.length;
          if (uploaded) setStatus(`${uploaded} of ${selection.length} files uploaded.`);
          setError(failures.join("\n"));
          return;
        }
      }
      setStatus(mode === "create" ? "Folder created." : `${selection.length} ${selection.length === 1 ? "file" : "files"} uploaded.`);
    } catch (cause) {
      setError(apiErrorMessage(cause, "Couldn’t create the folder."));
    } finally {
      try {
        if (changed) await onAdded();
      } finally {
        setPending(false);
      }
    }
  }

  const directoryAttributes = directory ? { webkitdirectory: "" } : {};
  return (
    <dialog
      ref={dialog}
      aria-labelledby={titleId}
      onCancel={(event) => { if (pending) event.preventDefault(); }}
      onClose={() => { if (!dialog.current?.open) onClose(); }}
      className="fixed inset-0 m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-lg overflow-auto overscroll-contain rounded-xl border bg-card p-5 text-card-foreground shadow-lg backdrop:bg-black/40 sm:p-6"
    >
      <header className="mb-4 grid gap-1">
        <h2 id={titleId} className="text-lg font-semibold">{title}</h2>
        <p className="wrap-anywhere text-sm text-muted-foreground">
          {folder ? `${connection.name} / ${folder}` : connection.name}
        </p>
      </header>
      <form onSubmit={submit} className="grid gap-4">
        {connection.provider === "sftp" && passphrase === undefined && (
          <Field>
            <FieldLabel htmlFor={passphraseId}>SSH key passphrase (if required)</FieldLabel>
            <Input id={passphraseId} name="passphrase" type="password" disabled={pending} />
          </Field>
        )}
        {mode === "create" ? (
          <Field>
            <FieldLabel htmlFor={nameId}>Folder name</FieldLabel>
            <Input id={nameId} name="name" required disabled={pending} />
          </Field>
        ) : (
          <div
            {...getRootProps({
              className: `grid justify-items-center gap-3 rounded-lg border border-dashed p-6 text-center ${isDragActive ? "bg-muted" : ""}`,
            })}
          >
            <input {...getInputProps()} {...directoryAttributes} />
            <p className="text-sm">{directory ? "Drop a folder here" : "Drop files here"}</p>
            <Button type="button" variant="outline" disabled={pending} onClick={open}>
              {directory ? <FolderOpen aria-hidden="true" data-icon="inline-start" /> : <Files aria-hidden="true" data-icon="inline-start" />}
              {directory ? "Choose folder" : "Choose files"}
            </Button>
            {selection.length > 0 && (
              <p className="max-w-full wrap-anywhere text-sm text-muted-foreground">
                {directory ? `${selection[0].path.split("/")[0]} · ` : ""}
                {selection.length} {selection.length === 1 ? "file" : "files"} selected
              </p>
            )}
          </div>
        )}
        {pending && <p role="status" className="text-sm">{mode === "create" ? "Creating folder…" : "Uploading…"}</p>}
        {status && <p role="status" className="text-sm">{status}</p>}
        {error && <FieldError className="whitespace-pre-wrap wrap-anywhere">{error}</FieldError>}
        <div className="flex flex-wrap justify-end gap-2">
          <Button type="button" variant="outline" disabled={pending} onClick={() => dialog.current?.close()}><X aria-hidden="true" data-icon="inline-start" /> Close</Button>
          <Button type="submit" disabled={pending || (mode !== "create" && !selection.length)}>
            {mode === "create" ? <FolderPlus aria-hidden="true" data-icon="inline-start" /> : <Upload aria-hidden="true" data-icon="inline-start" />}
            {mode === "create" ? "Create folder" : "Upload"}
          </Button>
        </div>
      </form>
    </dialog>
  );
}

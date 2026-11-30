import { Download, Ellipsis, Eye, Trash2 } from "lucide-react";
import { flushSync } from "react-dom";
import { useEffect, useId, useRef, useState } from "react";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { FieldError } from "@/components/ui/field";
import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@/components/ui/popover";
import { api } from "@/lib/axios";
import { DIRECT_API } from "@/utils/constants";
import { apiErrorMessage } from "@/utils/errors";
import { formatFileSize, mediaPreviewType, type FileEntry } from "@/utils/files";

type Selection = { entry: FileEntry; path: string };
export type FileAction = Selection & { kind: "preview" | "download" | "delete" };

export function FileActions({ entry, path, onAction }: Selection & {
  onAction: (action: FileAction) => void;
}) {
  const trigger = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);

  function choose(kind: FileAction["kind"]) {
    flushSync(() => setOpen(false));
    trigger.current?.focus();
    onAction({ kind, entry, path });
  }

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger render={<Button ref={trigger} size="icon" variant="ghost" />} aria-label={`Actions for ${entry.name}`}>
        <Ellipsis aria-hidden="true" />
      </PopoverTrigger>
      {open && (
        <PopoverContent align="end" className="w-40 gap-1">
          <PopoverTitle className="sr-only">Actions for {entry.name}</PopoverTitle>
          {mediaPreviewType(entry) && (
            <Button variant="ghost" className="justify-start" onClick={() => choose("preview")}>
              <Eye aria-hidden="true" data-icon="inline-start" /> Preview
            </Button>
          )}
          <Button variant="ghost" className="justify-start" onClick={() => choose("download")}>
            <Download aria-hidden="true" data-icon="inline-start" /> Download
          </Button>
          <Button variant="ghost" className="justify-start text-destructive" onClick={() => choose("delete")}>
            <Trash2 aria-hidden="true" data-icon="inline-start" /> Delete
          </Button>
        </PopoverContent>
      )}
    </Popover>
  );
}

export function FileActionDialog({ action, connectionId, passphrase, onClose, onDeleted }: {
  action: FileAction;
  connectionId: string;
  passphrase?: string;
  onClose: () => void;
  onDeleted: () => Promise<unknown>;
}) {
  const titleId = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const [pending, setPending] = useState(action.kind !== "delete");
  const [error, setError] = useState("");
  const [url, setUrl] = useState("");
  const { entry, kind, path } = action;

  useEffect(() => {
    if (kind === "delete") return;
    const element = dialog.current;
    element?.showModal();
    return () => element?.close();
  }, [kind]);

  useEffect(() => {
    if (kind === "delete") return;
    const controller = new AbortController();
    api.post<{ url: string }>(`${DIRECT_API}/files/transfer`, {
      connectionId, passphrase: passphrase ?? "", path, directory: entry.directory, preview: kind === "preview",
    }, { signal: controller.signal })
      .then(({ data }) => setUrl(data.url))
      .catch((cause) => {
        if (!controller.signal.aborted) setError(apiErrorMessage(cause, "Couldn’t open the item."));
      })
      .finally(() => { if (!controller.signal.aborted) setPending(false); });
    return () => controller.abort();
  }, [connectionId, entry.directory, kind, passphrase, path]);

  async function remove() {
    setPending(true);
    setError("");
    try {
      await api.delete(`${DIRECT_API}/files`, {
        data: { connectionId, passphrase: passphrase ?? "", path, directory: entry.directory },
      });
      onClose();
    } catch (cause) {
      setError(apiErrorMessage(cause, "Couldn’t delete the item."));
    } finally {
      await onDeleted();
      setPending(false);
    }
  }

  const media = mediaPreviewType(entry);
  if (kind === "delete") {
    return (
      <AlertDialog
        open
        onOpenChange={(open) => {
          if (!open && !pending) onClose();
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">
              Delete {entry.name}?
            </AlertDialogTitle>
            <AlertDialogDescription>
              {entry.directory
                ? "This permanently deletes the folder and everything inside it."
                : "This permanently deletes the file."}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {pending && <p role="status" className="text-sm">Deleting…</p>}
          {error && <FieldError>{error}</FieldError>}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={pending}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={pending}
              onClick={() => void remove()}
            >
              {pending ? "Deleting…" : "Delete"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    );
  }

  return (
    <dialog
      ref={dialog}
      aria-labelledby={titleId}
      onClose={() => { if (!dialog.current?.open) onClose(); }}
      className={`fixed inset-0 m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] overflow-auto rounded-xl border bg-card p-5 text-card-foreground shadow-lg backdrop:bg-black/40 ${kind === "preview" ? "max-w-4xl" : "max-w-md"}`}
    >
      <div className="grid gap-4">
        <h2 id={titleId} className="wrap-anywhere text-lg font-semibold">
          {kind === "preview" ? "Preview" : "Download"} {entry.name}
        </h2>
        {!entry.directory && (
          <p className="text-sm text-muted-foreground tabular-nums">{formatFileSize(entry.size)}</p>
        )}
        {pending && <p role="status" className="text-sm">Opening…</p>}
        {error && <FieldError>{error}</FieldError>}
        {kind === "preview" && url && !error && (
          media === "video" ? (
            <video src={url} controls playsInline preload="metadata" className="mx-auto max-h-[70dvh] w-full" onError={() => setError("This video couldn’t play in your browser.")} />
          ) : (
            <img src={url} alt={entry.name} className="mx-auto max-h-[70dvh] max-w-full object-contain" onError={() => setError("This image couldn’t be displayed.")} />
          )
        )}
        <div className="flex flex-wrap justify-end gap-2">
          <Button variant="outline" onClick={() => dialog.current?.close()}>
            Close
          </Button>
          {kind === "download" && url && (
            <Button render={<a href={url} download onClick={() => dialog.current?.close()} />} nativeButton={false}>
              {entry.directory ? "Download ZIP" : "Download file"}
            </Button>
          )}
        </div>
      </div>
    </dialog>
  );
}

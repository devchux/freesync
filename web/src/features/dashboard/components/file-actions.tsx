import { useModalDialog } from "../hooks/modal-dialog";
import { Download, Ellipsis, Eye, History, Info, RotateCcw, SquareCheck, Trash2, X } from "lucide-react";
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
import { createFileTransfer } from "../api/files";
import { apiErrorMessage } from "@/utils/errors";
import { formatFileSize, mediaPreviewType, type Selection } from "@/features/dashboard/lib/files";

export type FileAction = Selection & { kind: "preview" | "download" | "delete" | "select" | "info" };

export function FileActions({ entry, path, onAction, canTransfer = true, canPreview = canTransfer, canDelete = true, onRestore, onVersions, permanent = false }: Selection & {
  onAction: (action: FileAction) => void;
  canTransfer?: boolean;
  canPreview?: boolean;
  canDelete?: boolean;
  onRestore?: () => void;
  onVersions?: () => void;
  permanent?: boolean;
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
        <PopoverContent align="end" className={permanent || onVersions ? "w-52 gap-1" : "w-40 gap-1"}>
          <PopoverTitle className="sr-only">Actions for {entry.name}</PopoverTitle>
          <Button variant="ghost" className="justify-start" onClick={() => choose("info")}>
            <Info aria-hidden="true" data-icon="inline-start" /> View info
          </Button>
          {canPreview && mediaPreviewType(entry) && (
            <Button variant="ghost" className="justify-start" onClick={() => choose("preview")}>
              <Eye aria-hidden="true" data-icon="inline-start" /> Preview
            </Button>
          )}
          {canTransfer && <Button variant="ghost" className="justify-start" onClick={() => choose("download")}>
            <Download aria-hidden="true" data-icon="inline-start" /> Download
          </Button>}
          <Button variant="ghost" className="justify-start" onClick={() => choose("select")}>
            <SquareCheck aria-hidden="true" data-icon="inline-start" /> Select
          </Button>
          {onVersions && <Button variant="ghost" className="justify-start" onClick={() => {
            flushSync(() => setOpen(false));
            trigger.current?.focus();
            onVersions();
          }}>
            <History aria-hidden="true" data-icon="inline-start" /> Version history
          </Button>}
          {onRestore && <Button variant="ghost" className="justify-start" onClick={() => {
            flushSync(() => setOpen(false));
            trigger.current?.focus();
            onRestore();
          }}>
            <RotateCcw aria-hidden="true" data-icon="inline-start" /> Restore
          </Button>}
          {canDelete && <Button variant="ghost" className="justify-start text-destructive" onClick={() => choose("delete")}>
            <Trash2 aria-hidden="true" data-icon="inline-start" /> {permanent ? "Delete permanently" : "Delete"}
          </Button>}
        </PopoverContent>
      )}
    </Popover>
  );
}

export function DeleteItemsDialog<T extends Selection>({ items, removeItem, onClose, onDeleted, recursive = true, restoring = false, permanent = false, emptyStorage }: {
  items: T[];
  removeItem: (item: T) => Promise<unknown>;
  onClose: () => void;
  onDeleted: (deleted: T[]) => Promise<unknown>;
  recursive?: boolean;
  restoring?: boolean;
  emptyStorage?: string;
  permanent?: boolean;
}) {
  const [remaining, setRemaining] = useState(items);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [item] = remaining;

  const verb = restoring ? "Restore" : "Delete";
  const progress = restoring ? "Restoring…" : "Deleting…";

  async function remove() {
    setPending(true);
    setError("");
    const deleted: T[] = [];
    const failed: T[] = [];
    let failure = "";
    for (const target of remaining) {
      try {
        await removeItem(target);
        deleted.push(target);
      } catch (cause) {
        failed.push(target);
        failure ||= apiErrorMessage(cause, `Couldn’t ${verb.toLowerCase()} the item.`);
      }
    }
    await onDeleted(deleted);
    setPending(false);
    if (failed.length === 0) {
      onClose();
      return;
    }
    setRemaining(failed);
    setError(items.length === 1 ? failure : `Couldn’t ${verb.toLowerCase()} ${failed.length} of ${remaining.length} items. ${failure}`);
  }

  return (
    <AlertDialog open onOpenChange={(open) => { if (!open && !pending) onClose(); }}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle className="wrap-anywhere">
            {emptyStorage ? `Empty Trash in ${emptyStorage}?` : remaining.length === 1 ? `${verb} ${item.entry.name}?` : `${verb} ${remaining.length} items?`}
          </AlertDialogTitle>
          <AlertDialogDescription>
            {restoring ? "Items will return to the root of their storage. Existing items with the same name are protected." : !recursive ? "This permanently deletes the selected items. Shared drive folders must be empty." : remaining.length > 1
              ? "This permanently deletes the selected items, including everything inside selected folders."
              : item.entry.directory
                ? "This permanently deletes the folder and everything inside it."
                : "This permanently deletes the file."}
          </AlertDialogDescription>
        </AlertDialogHeader>
        {pending && <p role="status" className="text-sm">{progress}</p>}
        {error && <FieldError>{error}</FieldError>}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}><X aria-hidden="true" data-icon="inline-start" /> Cancel</AlertDialogCancel>
          <AlertDialogAction variant={restoring ? "default" : "destructive"} disabled={pending} onClick={() => void remove()}>
            {restoring && <RotateCcw aria-hidden="true" data-icon="inline-start" />}
            {pending ? progress : permanent ? "Delete permanently" : verb}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

export function FileActionDialog({ action, connectionId, passphrase, previewURL, onClose }: {
  action: Selection & { kind: "preview" | "download" };
  connectionId?: string;
  previewURL?: string;
  passphrase?: string;
  onClose: () => void;
}) {
  const titleId = useId();
  const [pending, setPending] = useState(true);
  const [error, setError] = useState("");
  const [url, setUrl] = useState("");
  const { entry, kind, path } = action;

  const dialog = useModalDialog(kind);

  useEffect(() => {
    const controller = new AbortController();
    const transfer = connectionId
      ? createFileTransfer({ entry, path }, connectionId, passphrase, kind === "preview", controller.signal).then(({ data }) => data.url)
      : Promise.resolve(previewURL ?? "");
    transfer.then((url) => setUrl(url))
      .catch((cause) => {
        if (!controller.signal.aborted) setError(apiErrorMessage(cause, "Couldn’t open the item."));
      })
      .finally(() => { if (!controller.signal.aborted) setPending(false); });
    return () => controller.abort();
  }, [connectionId, entry.directory, kind, passphrase, path, previewURL]);

  const media = mediaPreviewType(entry);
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
            <X aria-hidden="true" data-icon="inline-start" />
            Close
          </Button>
          {kind === "download" && url && (
            <Button render={<a href={url} download onClick={() => dialog.current?.close()} />} nativeButton={false}>
              <Download aria-hidden="true" data-icon="inline-start" />
              {entry.directory ? "Download ZIP" : "Download file"}
            </Button>
          )}
        </div>
      </div>
    </dialog>
  );
}

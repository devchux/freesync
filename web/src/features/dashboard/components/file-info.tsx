import { Info, X } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { fileExtension, formatFileSize, type FileEntry } from "@/features/dashboard/lib/files";

export type ItemDetails = { entry: FileEntry; path: string; storage?: string };

export function itemKind(entry: FileEntry) {
  const extension = fileExtension(entry.name);
  return entry.directory ? "Folder" : extension ? `${extension.toUpperCase()} file` : "File";
}

export function itemDate(value?: string) {
  return value && !value.startsWith("0001-") ? new Date(value).toLocaleString() : "Unavailable";
}

export function FileInfoDialog({ entry, path, storage, onClose }: ItemDetails & { onClose: () => void }) {
  const title = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const element = dialog.current;
    element?.showModal();
    return () => element?.close();
  }, []);

  const details = [
    ["Kind", itemKind(entry)],
    ...(storage ? [["Storage", storage]] : []),
    ["Path", path],
    ...(!entry.directory ? [["Size", formatFileSize(entry.size)]] : []),
    ["Date created", itemDate(entry.created)],
    ["Date modified", itemDate(entry.modified)],
  ];

  return (
    <dialog ref={dialog} aria-labelledby={title} onClose={() => { if (!dialog.current?.open) onClose(); }}
      className="fixed inset-0 m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-md overflow-auto rounded-xl border bg-card p-5 text-card-foreground shadow-lg backdrop:bg-black/40">
      <p className="text-sm text-muted-foreground">Item details</p>
      <h2 id={title} className="mt-1 wrap-anywhere text-lg font-semibold">{entry.name}</h2>
      <dl className="my-4 divide-y text-sm">
        {details.map(([label, value]) => (
          <div key={label} className="grid grid-cols-[7rem_minmax(0,1fr)] gap-3 py-2.5">
            <dt className="text-muted-foreground">{label}</dt>
            <dd className="wrap-anywhere">{value}</dd>
          </div>
        ))}
      </dl>
      <div className="flex justify-end">
        <Button variant="outline" onClick={() => dialog.current?.close()}><X aria-hidden="true" data-icon="inline-start" /> Close</Button>
      </div>
    </dialog>
  );
}

export function ViewInfo(item: ItemDetails) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant="ghost" className="min-h-11 shrink-0" aria-label={`View info for ${item.entry.name}`} onClick={() => setOpen(true)}>
        <Info aria-hidden="true" data-icon="inline-start" />
        View info
      </Button>
      {open && <FileInfoDialog {...item} onClose={() => setOpen(false)} />}
    </>
  );
}

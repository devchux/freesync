import { Eye, Grid2X2, List, RotateCcw, Trash2 } from "lucide-react";
import { useId, useState } from "react";
import { Link, type To } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatFileSize, mediaPreviewType, type FileView, type Selection } from "@/features/dashboard/lib/files";
import type { SavedConnection } from "../types";
import { FileActions, type FileAction } from "./file-actions";
import { FileThumbnail, FileVisual } from "./file-visual";

export function FileViewToggle({ view, setView }: {
  view: FileView;
  setView: (view: FileView) => void;
}) {
  return (
    <div
      role="group"
      aria-label="File view"
      className="flex shrink-0 gap-1 rounded-lg border p-1"
    >
      <Button
        type="button"
        size="icon"
        variant={view === "grid" ? "secondary" : "ghost"}
        aria-label="Grid view"
        aria-pressed={view === "grid"}
        onClick={() => setView("grid")}
      >
        <Grid2X2 aria-hidden="true" />
      </Button>
      <Button
        type="button"
        size="icon"
        variant={view === "list" ? "secondary" : "ghost"}
        aria-label="List view"
        aria-pressed={view === "list"}
        onClick={() => setView("list")}
      >
        <List aria-hidden="true" />
      </Button>
    </div>
  );
}

type ListingItem = Selection & {
  id: string;
  href?: To;
  location?: string;
  connection?: SavedConnection;
  passphrase?: string;
  canTransfer?: boolean;
  canDelete?: boolean;
  canPreview?: boolean;
};

export function FileListing<T extends ListingItem>({ items, view, label, onOpen, onDelete, onRestore, onVersions, permanent }: {
  items: T[];
  view: FileView;
  label: string;
  onOpen: (kind: "preview" | "download" | "info", item: T) => void;
  onDelete: (items: T[]) => void;
  onRestore?: (items: T[]) => void;
  onVersions?: (item: T) => void;
  permanent?: boolean;
}) {
  const id = useId();
  const [selected, setSelected] = useState<Set<string>>(() => new Set());
  const selectedItems = items.filter((item) => selected.has(item.id));
  const selecting = selectedItems.length > 0;
  const allSelected = selecting && selectedItems.length === items.length;
  const deletable = selectedItems.every((item) => item.canDelete !== false) ? selectedItems : [];

  function setItemSelected(id: string, checked: boolean) {
    setSelected((previous) => {
      const next = new Set(previous);
      if (checked) next.add(id);
      else next.delete(id);
      return next;
    });
  }

  function handleAction(kind: FileAction["kind"], item: T) {
    if (kind === "select") setItemSelected(item.id, true);
    else if (kind === "delete") onDelete([item]);
    else onOpen(kind, item);
  }

  function itemCheckbox(item: T) {
    return (
      <Checkbox
        aria-label={`Select ${item.entry.name}`}
        checked={selected.has(item.id)}
        onCheckedChange={(checked) => setItemSelected(item.id, checked)}
      />
    );
  }

  return (
    <>
      {selecting && (
        <div role="group" aria-label="Selection actions" className="flex flex-wrap items-center gap-3">
          <Label>
            <Checkbox
              aria-labelledby={`${id}-select-all`}
              checked={allSelected}
              indeterminate={!allSelected}
              onCheckedChange={() => setSelected(new Set(allSelected ? [] : items.map(({ id }) => id)))}
            />
            <span id={`${id}-select-all`}>Select All</span>
          </Label>
          {onRestore && deletable.length > 0 && <Button variant="outline" onClick={() => onRestore(deletable)}>
            <RotateCcw aria-hidden="true" data-icon="inline-start" /> Restore
          </Button>}
          {deletable.length > 0 && <Button variant="destructive" onClick={() => onDelete(deletable)}>
            <Trash2 aria-hidden="true" data-icon="inline-start" /> {permanent ? "Delete permanently" : "Delete"}
          </Button>}
        </div>
      )}
      {view === "grid" ? (
        <ul
          aria-label={label}
          className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,7rem),1fr))] gap-x-3 gap-y-4 sm:grid-cols-[repeat(auto-fill,minmax(8rem,1fr))]"
        >
          {items.map((item) => {
            const { entry } = item;
            const visual = (
              item.connection ? (
                <FileThumbnail entry={entry} connection={item.connection} path={item.path} passphrase={item.passphrase} />
              ) : (
                <div className="grid h-20 w-full place-items-center sm:h-24"><FileVisual entry={entry} /></div>
              )
            );
            const details = (
              <span className="grid min-w-0 justify-items-center gap-1">
                <span
                  className="line-clamp-2 wrap-anywhere text-sm leading-snug"
                  title={entry.name}
                >
                  {entry.name}
                </span>
                {item.location && <span className="line-clamp-2 wrap-anywhere text-xs text-muted-foreground" title={item.location}>{item.location}</span>}
                {!entry.directory && (
                  <span className="text-xs text-muted-foreground tabular-nums">
                    {formatFileSize(entry.size)}
                  </span>
                )}
              </span>
            );
            return (
              <li key={item.id} className="relative min-w-0 pt-7">
                {selecting && <div className="absolute start-2 top-2">{itemCheckbox(item)}</div>}
                <div className="absolute end-0 top-0">
                  <FileActions {...item} onVersions={onVersions && !item.entry.directory ? () => onVersions(item) : undefined} permanent={permanent} onRestore={onRestore && item.canDelete !== false ? () => onRestore([item]) : undefined} onAction={({ kind }) => handleAction(kind, item)} />
                </div>
                {entry.directory && item.href ? (
                  <Link
                    to={item.href}
                    className="flex h-full flex-col items-center gap-2 rounded-xl px-2 py-2 text-center hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                  >
                    {visual}
                    {details}
                  </Link>
                ) : (item.canPreview ?? item.canTransfer ?? true) && mediaPreviewType(entry) ? (
                  <button
                    type="button"
                    className="flex h-full w-full flex-col items-center gap-2 rounded-xl px-2 py-2 text-center hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                    onClick={() => handleAction("preview", item)}
                  >
                    <div className="relative w-full">
                      {visual}
                      <span className="absolute end-0 bottom-0 grid size-6 place-items-center rounded-md border bg-background">
                        <Eye aria-hidden="true" className="size-3.5" />
                      </span>
                    </div>
                    {details}
                  </button>
                ) : (
                  <div className="flex h-full flex-col items-center gap-2 rounded-xl px-2 py-2 text-center">
                    {visual}
                    {details}
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      ) : (
        <div className="min-w-0 rounded-lg border">
          <Table>
            <TableCaption className="sr-only">
              {label}
            </TableCaption>
            <TableHeader>
              <TableRow>
                {selecting && <TableHead scope="col" className="w-10"><span className="sr-only">Selection</span></TableHead>}
                <TableHead scope="col" className="px-3">
                  Name
                </TableHead>
                <TableHead scope="col" className="px-3 text-end">
                  Size
                </TableHead>
                <TableHead scope="col" className="w-12"><span className="sr-only">Actions</span></TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((item) => {
                const { entry } = item;
                const name = (
                  <>
                    <FileVisual entry={entry} compact />
                    <span className="min-w-0 wrap-anywhere">{entry.name}{item.location && <span className="block text-xs font-normal text-muted-foreground">{item.location}</span>}</span>
                  </>
                );
                return (
                  <TableRow key={item.id}>
                    {selecting && <TableCell className="ps-3">{itemCheckbox(item)}</TableCell>}
                    <TableHead
                      scope="row"
                      className="whitespace-normal px-3"
                    >
                      {entry.directory && item.href ? (
                        <Link
                          to={item.href}
                          className="flex min-h-11 items-center gap-2 rounded-sm py-2 hover:underline"
                        >
                          {name}
                        </Link>
                      ) : (item.canPreview ?? item.canTransfer ?? true) && mediaPreviewType(entry) ? (
                        <button type="button" className="flex min-h-11 items-center gap-2 py-2 text-start hover:underline" onClick={() => handleAction("preview", item)}>
                          <Eye aria-hidden="true" className="size-4 shrink-0" />
                          {name}
                        </button>
                      ) : (
                        <span className="flex min-h-11 items-center gap-2 py-2">
                          {name}
                        </span>
                      )}
                    </TableHead>
                    <TableCell className="px-3 text-end text-muted-foreground tabular-nums">
                      {entry.directory ? "—" : formatFileSize(entry.size)}
                    </TableCell>
                    <TableCell><FileActions {...item} onVersions={onVersions && !item.entry.directory ? () => onVersions(item) : undefined} permanent={permanent} onRestore={onRestore && item.canDelete !== false ? () => onRestore([item]) : undefined} onAction={({ kind }) => handleAction(kind, item)} /></TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}
    </>
  );
}

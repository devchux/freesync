import { useState, type ReactNode } from "react";
import { useMutation } from "@tanstack/react-query";
import { RefreshCw, Trash2 } from "lucide-react";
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
import { StatusMessage } from "@/components/ui/status";
import { apiErrorMessage } from "@/utils/errors";
import type { ItemDetails } from "./file-info";
import type { SavedConnection } from "../types";

type TrashItem = ItemDetails & { storage: string; connection?: SavedConnection; implicit?: boolean };

type TrashGroup = {
  name: string;
  items: TrashItem[];
  writable: boolean;
};

export function TrashListing({
  items, writableDrives, pending, refreshing, failed, refresh, connectionErrors, remove, onRemoved,
}: {
  items: TrashItem[];
  writableDrives: readonly string[];
  pending: boolean;
  refreshing: boolean;
  failed: boolean;
  refresh: () => void;
  connectionErrors: ReactNode;
  remove: (item: TrashItem) => Promise<void>;
  onRemoved: () => Promise<void>;
}) {
  const [target, setTarget] = useState<TrashGroup>();
  const groups = new Map<string, TrashGroup>();
  for (const item of items) {
    const id = JSON.stringify([item.connection?.id, item.storage]);
    let group = groups.get(id);
    if (!group) {
      group = { name: item.storage, items: [], writable: Boolean(item.connection || writableDrives.includes(item.storage)) };
      groups.set(id, group);
    }
    group.items.push(item);
  }

  const empty = useMutation({
    mutationFn: async (group: TrashGroup) => {
      // Direct storage deletes folders recursively. Managed storage deletes
      // individual objects and requires children to be removed before markers.
      const entries = group.items[0]?.connection
        ? group.items.filter((item) => item.path.split("/").length === 3)
        : group.items.filter((item) => !item.implicit).sort((a, b) =>
          b.path.split("/").length - a.path.split("/").length);
      for (const item of entries) {
        await remove(item);
      }
    },
    onSettled: async () => {
      try {
        await onRemoved();
      } finally {
        setTarget(undefined);
      }
    },
  });

  return (
    <section className="grid gap-5">
      <header className="dashboard-heading flex flex-wrap items-center justify-between gap-3">
        <div className="grid gap-1">
          <h1>Trash</h1>
          <p className="text-sm text-muted-foreground">Items from mounted drives appear here after syncing.</p>
        </div>
        <Button variant="outline" onClick={refresh} disabled={refreshing || empty.isPending}>
          <RefreshCw aria-hidden="true" data-icon="inline-start" />
          {failed ? "Retry" : "Refresh"}
        </Button>
      </header>
      {pending && <StatusMessage loading title="Loading Trash…" />}
      {failed && <StatusMessage error title="Couldn’t load all Trash folders">Refresh to try again.</StatusMessage>}
      {connectionErrors}
      {empty.isError && (
        <StatusMessage error title="Couldn’t finish emptying Trash">
          {apiErrorMessage(empty.error, "Some items may have been deleted. Refresh before retrying.")}
        </StatusMessage>
      )}
      {!pending && !failed && groups.size === 0 && <StatusMessage title="Trash is empty" />}
      {[...groups].map(([id, group]) => {
        const entries = group.items.filter((item) => item.path.split("/").length === 3);
        return (
          <section key={id} className="grid gap-3 rounded-lg border p-4">
            <header className="flex flex-wrap items-center justify-between gap-3">
              <h2 className="wrap-anywhere font-medium">{group.name}</h2>
              {group.writable && (
                <Button variant="outline" disabled={empty.isPending || refreshing} onClick={() => {
                  empty.reset();
                  setTarget(group);
                }}>
                  <Trash2 aria-hidden="true" data-icon="inline-start" />
                  Empty Trash
                </Button>
              )}
            </header>
            <ul className="divide-y text-sm">
              {entries.map((item) => (
                <li key={item.path} className="flex items-center justify-between gap-3 py-2">
                  <span className="wrap-anywhere">{item.entry.name}</span>
                  <span className="shrink-0 text-muted-foreground">{item.entry.directory ? "Folder" : "File"}</span>
                </li>
              ))}
            </ul>
          </section>
        );
      })}
      <AlertDialog open={Boolean(target)} onOpenChange={(open) => {
        if (!open && !empty.isPending) setTarget(undefined);
      }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Empty Trash in {target?.name}?</AlertDialogTitle>
            <AlertDialogDescription>
              This permanently deletes the listed items and their contents from this storage.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={empty.isPending}>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={empty.isPending} onClick={() => {
              if (target) empty.mutate(target);
            }}>
              {empty.isPending ? "Deleting…" : "Permanently delete"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  );
}

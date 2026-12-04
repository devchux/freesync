import { Copy, Ellipsis, FolderOpen, HardDrive, Unplug, X } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { flushSync } from "react-dom";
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
import { Button, buttonVariants } from "@/components/ui/button";
import {
  Popover,
  PopoverContent,
  PopoverTitle,
  PopoverTrigger,
} from "@/components/ui/popover";
import { toast } from "@/components/ui/toast";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Separator } from "@/components/ui/separator";
import { QUERY_KEYS } from "@/utils/constants";
import { STORAGE_PROVIDERS } from "@/features/dashboard/lib/storage-providers";
import { mountIsActive } from "@/features/dashboard/lib/storage";
import { storageFilesURL } from "@/utils/urls";
import type { SavedConnection } from "../types";
import { useMountStatus, useStopMount } from "../hooks/mount";
import { StorageItemsDialog, storageActions, type StorageAction } from "./add-storage-items";
import { MountConnection } from "./mount";

export function ConnectionMounts({
  connections,
}: {
  connections: SavedConnection[];
}) {
  const queryClient = useQueryClient();
  const [storageAction, setStorageAction] = useState<{ connection: SavedConnection; mode: StorageAction }>();
  const dialog = useRef<HTMLDialogElement>(null);
  const activeAction = useRef<SavedConnection | null>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const [openPopover, setOpenPopover] = useState<string | null>(null);
  const titleId = useId();
  const [action, setAction] = useState<SavedConnection | null>(null);
  const [unmountConnection, setUnmountConnection] = useState<SavedConnection | null>(null);
  const status = useMountStatus();
  const stop = useStopMount();
  const busy = mountIsActive(status.data);
  const mountFailed = status.data?.state === "error";
  const mountFailureShown = useRef(false);

  useEffect(() => {
    if (!mountFailed) {
      mountFailureShown.current = false;
      return;
    }
    if (mountFailureShown.current) return;
    mountFailureShown.current = true;
    toast.add({
      type: "error",
      title: "Couldn’t mount the connection",
      description: "Check the FreeSync terminal for details, then try again.",
      priority: "high",
    });
  }, [mountFailed]);

  function openAction(next: SavedConnection) {
    activeAction.current = next;
    setAction(next);
    dialog.current?.showModal();
  }

  function selectAction(next: SavedConnection) {
    flushSync(() => setOpenPopover(null));
    trigger.current?.focus();
    openAction(next);
  }

  function selectUnmount(next: SavedConnection) {
    flushSync(() => setOpenPopover(null));
    trigger.current?.focus();
    setUnmountConnection(next);
  }

  async function unmount() {
    try {
      await stop.mutateAsync();
      setUnmountConnection(null);
    } catch {
      toast.add({
        type: "error",
        title: "Couldn’t unmount the connection",
        description: "Close files using the drive, then try again.",
        priority: "high",
      });
    }
  }

  async function copyPath(path: string) {
    try {
      await navigator.clipboard.writeText(path);
      toast.add({ type: "success", title: "Path copied" });
    } catch {
      toast.add({
        type: "error",
        title: "Couldn’t copy the path",
        description: "Select and copy it manually.",
      });
    }
  }

  return (
    <>
      <div className="min-w-0 rounded-lg border">
        <Table>
          <TableCaption className="sr-only">Storage connections</TableCaption>
          <TableHeader>
            <TableRow>
              <TableHead scope="col" className="px-3 sm:px-4">
                Connection name
              </TableHead>
              <TableHead scope="col" className="px-3 sm:px-4">
                Provider
              </TableHead>
              <TableHead scope="col" className="px-3 sm:px-4">
                Path
              </TableHead>
              <TableHead scope="col" className="px-3 sm:px-4">
                Actions
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {connections.map((connection) => {
              const mounted = status.data?.state === "mounted" &&
                status.data.connectionId === connection.id;
              const transitioning = status.data?.connectionId === connection.id &&
                (status.data.state === "starting" || status.data.state === "stopping");
              return (
                <TableRow key={connection.id}>
                  <TableHead
                    scope="row"
                    className="min-w-24 whitespace-normal wrap-anywhere px-3 py-2 sm:px-4"
                  >
                    {connection.name}
                  </TableHead>
                  <TableCell className="whitespace-normal px-3 text-muted-foreground sm:px-4">
                    {STORAGE_PROVIDERS[connection.provider]?.label ??
                      connection.provider}
                  </TableCell>
                  <TableCell className="px-3 sm:px-4">
                    {mounted && status.data?.location ? (
                      <div className="flex min-w-0 items-center gap-1">
                        <code className="min-w-0 truncate text-xs" title={status.data.location}>
                          {status.data.location}
                        </code>
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-sm"
                          aria-label={`Copy mounted path for ${connection.name}`}
                          onClick={() => void copyPath(status.data!.location!)}
                        >
                          <Copy aria-hidden="true" />
                        </Button>
                      </div>
                    ) : (
                      <span className="text-muted-foreground">Not mounted</span>
                    )}
                  </TableCell>
                  <TableCell className="px-3 sm:px-4">
                    <Popover
                      open={openPopover === connection.id}
                      onOpenChange={(open) =>
                        setOpenPopover((current) =>
                          open
                            ? connection.id
                            : current === connection.id
                              ? null
                              : current,
                        )
                      }
                    >
                      <PopoverTrigger
                        aria-label={`Actions for ${connection.name}`}
                        render={
                          <Button type="button" variant="ghost" size="icon" />
                        }
                        onClick={(event) => {
                          trigger.current = event.currentTarget;
                        }}
                      >
                        <Ellipsis aria-hidden="true" />
                      </PopoverTrigger>
                      {openPopover === connection.id && (
                        <PopoverContent
                          align="end"
                          className="w-48 gap-1 motion-reduce:data-open:animate-none"
                        >
                          <PopoverTitle className="sr-only">
                            Actions for {connection.name}
                          </PopoverTitle>
                          <Link
                            to={storageFilesURL(connection.id)}
                            className={buttonVariants({ variant: "ghost", className: "justify-start" })}
                          >
                            <FolderOpen aria-hidden="true" data-icon="inline-start" />
                            Browse files
                          </Link>
                          <Separator />
                          {storageActions.map(({ mode, label, icon: Icon }) => (
                            <Button
                              key={mode}
                              type="button"
                              variant="ghost"
                              className="justify-start"
                              aria-haspopup="dialog"
                              onClick={() => {
                                flushSync(() => setOpenPopover(null));
                                trigger.current?.focus();
                                setStorageAction({ connection, mode });
                              }}
                            >
                              <Icon aria-hidden="true" data-icon="inline-start" />
                              {label}
                            </Button>
                          ))}
                          <Separator />
                          {status.data?.supported && (
                            <Button
                              type="button"
                              variant="ghost"
                              className="justify-start"
                              aria-haspopup="dialog"
                              disabled={transitioning || (!mounted && busy) || status.isError}
                              onClick={() => mounted ? selectUnmount(connection) : selectAction(connection)}
                            >
                              {mounted || status.data?.state === "stopping" ? <Unplug aria-hidden="true" data-icon="inline-start" /> : <HardDrive aria-hidden="true" data-icon="inline-start" />}
                              {transitioning
                                ? status.data?.state === "starting" ? "Mounting…" : "Unmounting…"
                                : mounted ? "Unmount" : "Mount"}
                            </Button>
                          )}
                        </PopoverContent>
                      )}
                    </Popover>
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      </div>

      {storageAction && (
        <StorageItemsDialog
          mode={storageAction.mode}
          connection={storageAction.connection}
          onClose={() => setStorageAction(undefined)}
          onAdded={() => queryClient.invalidateQueries({ queryKey: [...QUERY_KEYS.browse, storageAction.connection.id] })}
        />
      )}

      <AlertDialog
        open={Boolean(unmountConnection)}
        onOpenChange={(open) => {
          if (!open && !stop.isPending) setUnmountConnection(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Unmount {unmountConnection?.name}?</AlertDialogTitle>
            <AlertDialogDescription>
              Close files that are open from this connection before unmounting it.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={stop.isPending}><X aria-hidden="true" data-icon="inline-start" /> Cancel</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={stop.isPending}
              onClick={() => void unmount()}
            >
              <Unplug aria-hidden="true" data-icon="inline-start" />
              {stop.isPending ? "Unmounting…" : "Unmount"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <dialog
        ref={dialog}
        aria-labelledby={titleId}
        onClose={() => {
          if (dialog.current?.open) return;
          activeAction.current = null;
          setAction(null);
        }}
        className="fixed inset-0 m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-lg overflow-auto overscroll-contain rounded-xl border bg-card p-5 text-card-foreground shadow-lg backdrop:bg-black/40 sm:p-6"
      >
        <div className="grid gap-4">
          <header className="flex items-start justify-between gap-3">
            <div className="min-w-0">
              <h2 id={titleId} className="text-lg font-semibold">
                Mount connection
              </h2>
              {action && (
                <p className="wrap-anywhere text-sm text-muted-foreground">
                  {action.name}
                </p>
              )}
            </div>
            <Button
              type="button"
              variant="ghost"
              onClick={() => dialog.current?.close()}
            >
              <X aria-hidden="true" data-icon="inline-start" />
              Close
            </Button>
          </header>
          {action && (
            <MountConnection
              key={action.id}
              connection={action}
              status={status.data}
              disabled={busy || status.isError}
              onClose={() => {
                if (activeAction.current === action) dialog.current?.close();
              }}
            />
          )}

        </div>
      </dialog>
    </>
  );
}

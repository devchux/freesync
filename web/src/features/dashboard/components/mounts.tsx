import { useQueryClient } from "@tanstack/react-query";
import { Ellipsis } from "lucide-react";
import { useId, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { flushSync } from "react-dom";
import { Button, buttonVariants } from "@/components/ui/button";
import {
  Popover,
  PopoverContent,
  PopoverTitle,
  PopoverTrigger,
} from "@/components/ui/popover";
import { StatusMessage } from "@/components/ui/status";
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
import { QUERY_KEYS, STORAGE_PROVIDERS } from "@/utils/constants";
import { mountIsActive, mountLabel } from "@/utils/storage";
import { storageFilesURL } from "@/utils/urls";
import type { SavedConnection } from "../types";
import { useMountStatus } from "../hooks/storage";
import { StorageItemsDialog, storageActions, type StorageAction } from "./add-storage-items";
import { MountActivity } from "./mount-activity";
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
  const status = useMountStatus();
  const busy = mountIsActive(status.data);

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

  return (
    <>
      <MountActivity status={status.data} />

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
                Actions
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {connections.map((connection) => {
              const label = mountLabel(connection, status.data);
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
                          {status.data?.supported && (
                            <Button
                              type="button"
                              variant="ghost"
                              className="justify-start"
                              aria-haspopup="dialog"
                              disabled={busy || status.isError}
                              onClick={() =>
                                selectAction(connection)
                              }
                            >
                              {label}
                            </Button>
                          )}
                          <Link
                            to={storageFilesURL(connection.id)}
                            className={buttonVariants({ variant: "ghost", className: "justify-start" })}
                          >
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

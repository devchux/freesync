import { ChevronRight, Folder, Grid2X2, List } from "lucide-react";
import { useId, useState, type FormEvent } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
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
import { api } from "@/lib/axios";
import { DIRECT_API, QUERY_KEYS } from "@/utils/constants";
import { apiErrorMessage } from "@/utils/errors";
import { folderSearch, formatFileSize, mediaPreviewType, sortFileEntries, type FileEntry, type FileView } from "@/utils/files";
import type { SavedConnection } from "../types";
import { FileActionDialog, FileActions, type FileAction } from "./file-actions";
import { AddStorageItems } from "./add-storage-items";
import { FileThumbnail, FileVisual } from "./file-visual";

export function BrowseConnection({
  connection,
}: {
  connection: SavedConnection;
}) {
  const id = useId();
  const [params, setParams] = useSearchParams();
  const folder = params.get("folder") ?? "";
  const view = params.get("view") === "list" ? "list" : "grid";
  const [action, setAction] = useState<FileAction>();
  const [passphrase, setPassphrase] = useState<string>();
  const locked = connection.provider === "sftp" && passphrase === undefined;
  const listing = useQuery({
    queryKey: [...QUERY_KEYS.browse, connection.id, folder],
    queryFn: async ({ signal }) =>
      (
        await api.post<FileEntry[]>(
          `${DIRECT_API}/browse`,
          {
            connectionId: connection.id,
            folder,
            passphrase: passphrase ?? "",
          },
          { signal },
        )
      ).data,
    enabled: !locked,
    retry: false,
    gcTime: 0,
  });

  const entries = listing.data && sortFileEntries(listing.data);
  const parts = folder ? folder.split("/") : [];
  const breadcrumbs = [connection.name, ...parts];

  function setView(next: FileView) {
    const search = new URLSearchParams(params);
    if (next === "list") search.set("view", "list");
    else search.delete("view");
    setParams(search, { replace: true });
  }

  return (
    <section className="grid gap-5" aria-label="File browser">
      <h1 className="sr-only">Files in {connection.name}</h1>
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3 border-b pb-4">
        <nav aria-label="Folder path" className="min-w-0">
          <ol className="flex flex-wrap items-center gap-1 text-sm">
            <li>
              <Folder
                aria-hidden="true"
                className="me-1 size-4 text-muted-foreground"
              />
            </li>
            {breadcrumbs.map((label, index) => {
              const path = parts.slice(0, index).join("/");
              return (
                <li key={path} className="flex min-w-0 items-center gap-1">
                  {index > 0 && (
                    <ChevronRight
                      aria-hidden="true"
                      className="size-4 shrink-0 text-muted-foreground"
                    />
                  )}
                  {index === breadcrumbs.length - 1 ? (
                    <span
                      aria-current="location"
                      className="wrap-anywhere font-semibold"
                    >
                      {label}
                    </span>
                  ) : (
                    <Link
                      to={folderSearch(path, view)}
                      className="rounded-sm px-1 py-2 wrap-anywhere text-muted-foreground hover:text-foreground hover:underline"
                    >
                      {label}
                    </Link>
                  )}
                </li>
              );
            })}
          </ol>
        </nav>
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
      </div>

      {locked ? (
        <form
          onSubmit={(event: FormEvent<HTMLFormElement>) => {
            event.preventDefault();
            setPassphrase(
              String(new FormData(event.currentTarget).get("passphrase") ?? ""),
            );
          }}
          className="grid max-w-sm gap-3"
        >
          <Field>
            <FieldLabel htmlFor={id}>
              SSH key passphrase (if required)
            </FieldLabel>
            <Input id={id} name="passphrase" type="password" />
          </Field>
          <Button className="justify-self-start" type="submit">
            Open files
          </Button>
        </form>
      ) : (
        <>
          {listing.isPending && (
            <StatusMessage loading title="Loading folder…" />
          )}
          {listing.isError && (
            <div className="grid justify-items-start gap-3">
              <FieldError>
                {apiErrorMessage(
                  listing.error,
                  "Couldn’t list this folder. Try again.",
                )}
              </FieldError>
              <Button
                type="button"
                variant="outline"
                onClick={() =>
                  connection.provider === "sftp"
                    ? setPassphrase(undefined)
                    : void listing.refetch()
                }
              >
                Retry
              </Button>
            </div>
          )}
          {entries && !listing.isError && (
            <AddStorageItems
              key={folder}
              connection={connection}
              folder={folder}
              passphrase={passphrase}
              onAdded={listing.refetch}
            />
          )}
          {entries?.length === 0 && (
            <StatusMessage title="This folder is empty" />
          )}
          {entries &&
            entries.length > 0 &&
            (view === "grid" ? (
              <ul
                aria-label="Folder contents"
                className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,7rem),1fr))] gap-x-3 gap-y-4 sm:grid-cols-[repeat(auto-fill,minmax(8rem,1fr))]"
              >
                {entries.map((entry) => {
                  const path = folder ? `${folder}/${entry.name}` : entry.name;
                  const visual = (
                    <FileThumbnail
                      entry={entry}
                      connection={connection}
                      path={path}
                      passphrase={passphrase}
                    />
                  );
                  const details = (
                    <span className="grid min-w-0 justify-items-center gap-1">
                      <span
                        className="line-clamp-2 wrap-anywhere text-sm leading-snug"
                        title={entry.name}
                      >
                        {entry.name}
                      </span>
                      {!entry.directory && (
                        <span className="text-xs text-muted-foreground tabular-nums">
                          {formatFileSize(entry.size)}
                        </span>
                      )}
                    </span>
                  );
                  return (
                    <li key={path} className="relative min-w-0 pt-7">
                      <div className="absolute end-0 top-0">
                        <FileActions entry={entry} path={path} onAction={setAction} />
                      </div>
                      {entry.directory ? (
                        <Link
                          to={folderSearch(path, view)}
                          className="flex h-full flex-col items-center gap-2 rounded-xl px-2 py-2 text-center hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                        >
                          {visual}
                          {details}
                        </Link>
                      ) : mediaPreviewType(entry) ? (
                        <button
                          type="button"
                          className="flex h-full w-full flex-col items-center gap-2 rounded-xl px-2 py-2 text-center hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                          onClick={() => setAction({ kind: "preview", entry, path })}
                        >
                          {visual}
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
                    Folder contents
                  </TableCaption>
                  <TableHeader>
                    <TableRow>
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
                    {entries.map((entry) => {
                      const path = folder
                        ? `${folder}/${entry.name}`
                        : entry.name;
                      const name = (
                        <>
                          <FileVisual entry={entry} compact />
                          <span className="wrap-anywhere">{entry.name}</span>
                        </>
                      );
                      return (
                        <TableRow key={path}>
                          <TableHead
                            scope="row"
                            className="whitespace-normal px-3"
                          >
                            {entry.directory ? (
                              <Link
                                to={folderSearch(path, view)}
                                className="flex min-h-11 items-center gap-2 rounded-sm py-2 hover:underline"
                              >
                                {name}
                              </Link>
                            ) : mediaPreviewType(entry) ? (
                              <button type="button" className="flex min-h-11 items-center gap-2 py-2 text-start hover:underline" onClick={() => setAction({ kind: "preview", entry, path })}>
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
                          <TableCell><FileActions entry={entry} path={path} onAction={setAction} /></TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              </div>
            ))}
        </>
      )}
      {action && (
        <FileActionDialog
          action={action}
          connectionId={connection.id}
          passphrase={passphrase}
          onClose={() => setAction(undefined)}
          onDeleted={listing.refetch}
        />
      )}
    </section>
  );
}

import { ChevronRight, Folder, FolderOpen, RefreshCw } from "lucide-react";
import { useId, useState, type FormEvent } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { StatusMessage } from "@/components/ui/status";
import { api } from "@/lib/axios";
import { DIRECT_API, QUERY_KEYS } from "@/utils/constants";
import { apiErrorMessage } from "@/utils/errors";
import { folderSearch, sortFileEntries, type FileEntry } from "@/features/dashboard/lib/files";
import type { SavedConnection } from "../types";
import { FileInfoDialog } from "./file-info";
import { deleteConnectionItem, DeleteItemsDialog, FileActionDialog, type Selection } from "./file-actions";
import { AddStorageItems } from "./add-storage-items";
import { FileListing, FileViewToggle, useFileView } from "./file-listing";

export function BrowseConnection({
  connection,
}: {
  connection: SavedConnection;
}) {
  const [params] = useSearchParams();
  const folder = params.get("folder") ?? "";
  const [passphrase, setPassphrase] = useState<string>();
  return (
    <BrowseFolder
      key={JSON.stringify([connection.id, folder])}
      connection={connection}
      folder={folder}
      passphrase={passphrase}
      setPassphrase={setPassphrase}
    />
  );
}

function BrowseFolder({ connection, folder, passphrase, setPassphrase }: {
  connection: SavedConnection;
  folder: string;
  passphrase?: string;
  setPassphrase: (passphrase?: string) => void;
}) {
  const id = useId();
  const queryClient = useQueryClient();
  const { view, setView } = useFileView();
  const [action, setAction] = useState<Selection & { kind: "preview" | "download" | "info" }>();
  const [deleteItems, setDeleteItems] = useState<Selection[]>();
  const queryKey = [...QUERY_KEYS.browse, connection.id, folder];
  const locked = connection.provider === "sftp" && passphrase === undefined;
  const listing = useQuery({
    queryKey,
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
  const items = entries?.map((entry) => {
    const path = folder ? `${folder}/${entry.name}` : entry.name;
    return { entry, path, id: path, href: folderSearch(path, view), connection, passphrase };
  }) ?? [];

  async function refreshAfterDelete(deleted: Selection[]) {
    const deletedNames = new Set(deleted.map(({ entry }) => entry.name));
    queryClient.setQueriesData<FileEntry[]>({ queryKey, exact: true }, (current) =>
      current?.filter((entry) => !deletedNames.has(entry.name)),
    );
    await queryClient.invalidateQueries({ queryKey, exact: true });
  }

  const parts = folder ? folder.split("/") : [];
  const breadcrumbs = [connection.name, ...parts];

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
        <FileViewToggle view={view} setView={setView} />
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
            <FolderOpen aria-hidden="true" data-icon="inline-start" />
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
                <RefreshCw aria-hidden="true" data-icon="inline-start" />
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
          {entries?.length === 0 && <StatusMessage title="This folder is empty" />}
          {items.length > 0 && (
            <FileListing
              items={items}
              view={view}
              label="Folder contents"
              onOpen={(kind, item) => setAction({ ...item, kind })}
              onDelete={setDeleteItems}
            />
          )}
        </>
      )}
      {action?.kind === "info" && <FileInfoDialog {...action} storage={connection.name} onClose={() => setAction(undefined)} />}
      {action && action.kind !== "info" && (
        <FileActionDialog
          action={{ ...action, kind: action.kind }}
          connectionId={connection.id}
          passphrase={passphrase}
          onClose={() => setAction(undefined)}
        />
      )}
      {deleteItems && (
        <DeleteItemsDialog
          items={deleteItems}
          removeItem={(item) => deleteConnectionItem(item, connection.id, passphrase)}
          onClose={() => setDeleteItems(undefined)}
          onDeleted={refreshAfterDelete}
        />
      )}
    </section>
  );
}

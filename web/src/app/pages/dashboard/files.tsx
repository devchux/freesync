import { ArrowUp, KeyRound, RefreshCw, Trash2 } from "lucide-react";
import { useRef, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { StatusMessage } from "@/components/ui/status";
import { loadManagedDirectory, loadManagedInventory, managedItem } from "@/features/dashboard/api/drives";
import { FileInfoDialog, type ItemDetails } from "@/features/dashboard/components/file-info";
import { browseConnection, deleteConnectionItem } from "@/features/dashboard/api/files";
import { DeleteItemsDialog, FileActionDialog } from "@/features/dashboard/components/file-actions";
import { useFileView } from "@/features/dashboard/hooks/file-view";
import { FileVersionsDialog } from "@/features/dashboard/components/file-versions";
import { FileListing, FileViewToggle } from "@/features/dashboard/components/file-listing";
import { driveURL, storageFilesURL } from "@/utils/urls";
import { api } from "@/lib/axios";
import { DIRECT_API } from "@/utils/constants";
import type { SavedConnection } from "@/features/dashboard/types";
import { folderSearch, itemKind, type FileEntry } from "@/features/dashboard/lib/files";

type InventoryEntry = Omit<FileEntry, "name"> & { path: string };
function inventoryItem({ path, ...entry }: InventoryEntry, storage: string): InventoryItem {
  return { storage, path, entry: { ...entry, name: path.split("/").at(-1) ?? path } };
}

type InventoryItem = ItemDetails & { storage: string; connection?: SavedConnection; implicit?: boolean };

const pageSize = 100;
const orders = ["Name (A–Z)", "Name (Z–A)", "Date created (newest)", "Date modified (newest)", "Kind"] as const;
type Order = typeof orders[number];
const names = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });

async function loadItems(drives: readonly string[] | undefined, signal: AbortSignal, trash: boolean, scope: string | null, folder: string): Promise<InventoryItem[]> {
  if (!drives) {
    const { data } = await api.get<(Omit<FileEntry, "name"> & { storage: string; path: string })[]>(`${DIRECT_API}/catalog`, { signal, params: scope === null ? undefined : { storage: scope, folder } });
    return data.map(({ storage, ...entry }) => inventoryItem(entry, storage));
  }
  const sources = await Promise.all(drives.filter((drive) => scope === null || drive === scope).map(async (drive) => {
    if (!trash) {
      const entries: InventoryItem[] = [];
      let cursor = "";
      do {
        const page = await loadManagedDirectory(drive, folder, cursor, signal);
        entries.push(...page.Objects.map((object) => managedItem(drive, object)));
        cursor = page.Next;
      } while (cursor);
      return entries;
    }
    const objects = await loadManagedInventory(drive, signal, ".Trashes/");
    const entries = new Map<string, InventoryItem>(objects.map((object) => [object.Key, managedItem(drive, object)]));
    for (const { Key } of objects) {
      for (let slash = Key.indexOf("/"); slash >= 0; slash = Key.indexOf("/", slash + 1)) {
        const prefix = Key.slice(0, slash + 1);
        if (!entries.has(prefix)) entries.set(prefix, { ...managedItem(drive, { Key: prefix, Size: 0 }), implicit: true });
      }
    }
    return [...entries.values()];
  }));
  return sources.flat();
}

const selectStyle = "min-h-11 w-full rounded-lg border border-input bg-background px-3 text-sm focus-visible:outline-2 focus-visible:outline-ring";

export function FilesPage({ drives, writableDrives = [], connections = [], trash = false }: {
  drives?: readonly string[];
  writableDrives?: readonly string[];
  connections?: SavedConnection[];
  trash?: boolean;
}) {
  const { view, setView } = useFileView();
  const [params] = useSearchParams();
  const scope = params.get("storage");
  const folder = params.get("folder") ?? "";
  const queryClient = useQueryClient();
  const [action, setAction] = useState<{ kind: "info" | "preview" | "download"; item: InventoryItem }>();
  const [versionItem, setVersionItem] = useState<InventoryItem>();
  const [deleteItems, setDeleteItems] = useState<InventoryItem[]>();
  const [restoreItems, setRestoreItems] = useState<InventoryItem[]>();
  const [emptyStorage, setEmptyStorage] = useState<string>();
  const [search, setSearch] = useState("");
  const [kind, setKind] = useState("All items");
  const [dateField, setDateField] = useState<"modified" | "created">("modified");
  const [period, setPeriod] = useState("Any date");
  const [order, setOrder] = useState<Order>(orders[0]);
  const [pagination, setPagination] = useState({ scope, folder, page: 1 });
  const listing = useQuery({
    queryKey: ["files-inventory", drives ?? "catalog", trash, scope, folder],
    queryFn: ({ signal }) => loadItems(drives, signal, trash, scope, folder),
    enabled: !trash || drives !== undefined,
  });

  const passphrases = useRef(new Map<string, string>());
  const visibleConnections = scope === null ? connections : [];
  const remote = useQueries({
    queries: visibleConnections.map((connection) => ({
      queryKey: ["files-inventory", "connection", connection.id, trash],
      queryFn: async ({ signal }: { signal: AbortSignal }) => {
        const passphrase = passphrases.current.get(connection.id);
        if (!trash) {
          const entries = await browseConnection(connection.id, "", passphrase, signal);
          return entries.map((entry) => ({ storage: connection.name, path: entry.name, entry, connection }));
        }
        const { data } = await api.post<InventoryEntry[]>(
          `${DIRECT_API}/connections/${encodeURIComponent(connection.id)}/inventory`,
          { passphrase: passphrase ?? "", trash },
          { signal },
        );
        return data.map((entry) => ({ ...inventoryItem(entry, connection.name), connection }));
      },
      retry: false,
      refetchOnWindowFocus: false,
    })),
  });
  const allItems = [...(listing.data ?? []), ...remote.flatMap((source) => source.data ?? [])];
  const items = allItems.filter(({ path }) => trash
    ? /^\.Trashes\/\d+\/[^/]+$/.test(path)
    : path !== ".Trashes" && !path.startsWith(".Trashes/"));
  const pending = ((!trash || drives !== undefined) && listing.isPending) || remote.some((source) => source.isPending);
  const refreshing = listing.isFetching || remote.some((source) => source.isFetching);
  const failed = listing.isError || remote.some((source) => source.isError);

  const cutoff = Date.now() - (period === "Last 7 days" ? 7 : 30) * 86_400_000;
  const matching = items.filter(({ entry }) =>
    entry.name.toLocaleLowerCase().includes(search.trim().toLocaleLowerCase()) &&
    (kind === "All items" || entry.directory === (kind === "Folders")) &&
    (period === "Any date" || Date.parse(entry[dateField] ?? "") >= cutoff)
  ).sort(({ entry: a }, { entry: b }) => {
    if (order === orders[2] || order === orders[3]) {
      const field = order === orders[2] ? "created" : "modified";
      const difference = (Date.parse(b[field] ?? "") || -Infinity) - (Date.parse(a[field] ?? "") || -Infinity);
      if (difference) return difference;
    }
    if (order === "Kind") {
      const difference = names.compare(itemKind(a), itemKind(b));
      if (difference) return difference;
    }
    return names.compare(a.name, b.name) * (order === orders[1] ? -1 : 1);
  });

  function folderURL(storage?: string, path?: string) {
    const next = new URLSearchParams();
    if (storage !== undefined && path) {
      next.set("storage", storage);
      next.set("folder", path);
    }
    if (view === "list") next.set("view", view);
    return `?${next}`;
  }

  const totalPages = Math.max(1, Math.ceil(matching.length / pageSize));
  const page = pagination.scope === scope && pagination.folder === folder ? Math.min(pagination.page, totalPages) : 1;
  const offset = (page - 1) * pageSize;
  const goToPage = (page: number) => setPagination({ scope, folder, page });
  const visible = matching.slice(offset, offset + pageSize).map((item) => ({
    ...item,
    id: JSON.stringify([item.connection?.id, item.storage, item.path, item.entry.directory]),
    location: `${item.storage} · ${item.path}`,
    href: trash ? undefined : item.connection
      ? { pathname: storageFilesURL(item.connection.id), ...folderSearch(item.path, view) }
      : folderURL(item.storage, item.path),
    passphrase: item.connection && passphrases.current.get(item.connection.id),
    canTransfer: Boolean(item.connection || (drives && !item.entry.directory)),
    canPreview: Boolean(item.connection || drives),
    canDelete: Boolean(item.connection || writableDrives.includes(item.storage)),
  }));

  function managedFileURL(item: InventoryItem, action: string) {
    return `${driveURL(item.storage, action)}?${new URLSearchParams({ path: item.path })}`;
  }

  function refreshFiles() {
    if (!trash || drives !== undefined) void listing.refetch();
    for (const source of remote) void source.refetch();
  }

  const connectionErrors = visibleConnections.map((connection, index) => {
    const source = remote[index];
    if (!source.isError) return null;
    return (
      <section key={connection.id} className="grid gap-2 rounded-lg border p-3">
        <p role="alert" className="wrap-anywhere text-sm">Couldn’t list files in {connection.name}.</p>
        {connection.provider === "sftp" && (
          <form className="flex flex-wrap items-end gap-2" onSubmit={(event) => {
            event.preventDefault();
            const form = event.currentTarget;
            passphrases.current.set(connection.id, String(new FormData(form).get("passphrase") ?? ""));
            form.reset();
            void source.refetch();
          }}>
            <label className="grid gap-1 text-sm">
              SSH key passphrase
              <Input type="password" name="passphrase" required />
            </label>
            <Button type="submit" disabled={source.isFetching}>
              <KeyRound aria-hidden="true" data-icon="inline-start" /> Unlock connection
            </Button>
          </form>
        )}
      </section>
    );
  });

  const invalidateInventory = () => queryClient.invalidateQueries({ queryKey: ["files-inventory"] });
  const trashGroups = new Map<string, InventoryItem[]>();
  if (trash) {
    for (const item of items) {
      if (!item.connection && !writableDrives.includes(item.storage)) continue;
      const key = JSON.stringify([item.connection?.id, item.storage]);
      const group = trashGroups.get(key) ?? [];
      group.push(item);
      trashGroups.set(key, group);
    }
  }

  return (
    <section className="grid gap-5">
      <header className="dashboard-heading flex flex-wrap items-center justify-between gap-3">
        <h1>{trash ? "Trash" : "Files"}</h1>
        <div className="flex flex-wrap items-center gap-2">
          <FileViewToggle view={view} setView={setView} />
          <Button variant="outline" disabled={refreshing} onClick={refreshFiles}>
            <RefreshCw aria-hidden="true" data-icon="inline-start" />
            {failed ? "Retry" : "Refresh"}
          </Button>
        </div>
      </header>
      {scope !== null && (
        <div className="flex flex-wrap items-center gap-3">
          <Button variant="outline" render={<Link to={folderURL(scope, folder.split("/").slice(0, -1).join("/"))} />} nativeButton={false}>
            <ArrowUp aria-hidden="true" data-icon="inline-start" /> Up one level
          </Button>
          <span className="wrap-anywhere text-sm">{scope} · {folder}</span>
        </div>
      )}
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-[2fr_1fr_1fr_1fr_1fr]">
        <label className="grid gap-1.5 text-sm font-medium">
          Search
          <Input type="search" className="min-h-11" value={search} onChange={(event) => { setSearch(event.target.value); goToPage(1); }} />
        </label>
        <label className="grid gap-1.5 text-sm font-medium">
          Kind
          <select className={selectStyle} value={kind} onChange={(event) => { setKind(event.target.value); goToPage(1); }}>
            {["All items", "Files", "Folders"].map((value) => <option key={value}>{value}</option>)}
          </select>
        </label>
        <label className="grid gap-1.5 text-sm font-medium">
          Filter date by
          <select className={selectStyle} value={dateField} onChange={(event) => { setDateField(event.target.value === "created" ? "created" : "modified"); goToPage(1); }}>
            <option value="modified">Date modified</option>
            <option value="created">Date created</option>
          </select>
        </label>
        <label className="grid gap-1.5 text-sm font-medium">
          Date range
          <select className={selectStyle} value={period} onChange={(event) => { setPeriod(event.target.value); goToPage(1); }}>
            {["Any date", "Last 7 days", "Last 30 days"].map((value) => <option key={value}>{value}</option>)}
          </select>
        </label>
        <label className="grid gap-1.5 text-sm font-medium">
          Sort by
          <select className={selectStyle} value={order} onChange={(event) => { setOrder(event.target.value as Order); goToPage(1); }}>
            {orders.map((value) => <option key={value}>{value}</option>)}
          </select>
        </label>
      </div>
      {pending && <StatusMessage loading title={trash ? "Loading Trash…" : "Loading files…"} />}
      {listing.isError && <StatusMessage error title={drives ? "Couldn’t load shared drive files" : "Couldn’t load the local catalog"} />}
      {connectionErrors}
      {!pending && !matching.length && (items.length > 0 || !failed) && (
        <StatusMessage title={items.length ? "No matching items" : trash ? "Trash is empty" : "No files or folders yet"} />
      )}
      {trash && [...trashGroups].map(([key, group]) => (
        <div key={key} className="flex flex-wrap items-center gap-3">
          <span className="text-sm">{group[0].storage}</span>
          <Button variant="outline" disabled={refreshing} onClick={() => {
            setEmptyStorage(group[0].storage);
            setDeleteItems(group);
          }}>
            <Trash2 aria-hidden="true" data-icon="inline-start" /> Empty Trash
          </Button>
        </div>
      ))}
      {matching.length > 0 && (
        <div className="grid gap-3">
          <p aria-live="polite" className="text-sm text-muted-foreground">
            {offset + 1}–{Math.min(offset + pageSize, matching.length)} of {matching.length} {matching.length === 1 ? "item" : "items"}
          </p>
          <FileListing
            key={JSON.stringify([scope, folder, search, kind, dateField, period, order, page])}
            items={visible}
            view={view}
            label={trash ? "Trash files and folders" : "Files and folders"}
            permanent={trash}
            onVersions={drives && !trash ? setVersionItem : undefined}
            onRestore={trash ? setRestoreItems : undefined}
            onOpen={(kind, item) => {
              if (kind === "download" && !item.connection) {
                const link = document.createElement("a");
                link.href = managedFileURL(item, "download");
                link.download = item.entry.name;
                link.click();
              } else {
                setAction({ kind, item });
              }
            }}
            onDelete={(targets) => {
              if (trash) {
                setDeleteItems(targets);
                return;
              }
              const folders = new Set(targets.filter((item) => item.connection && item.entry.directory)
                .map((item) => JSON.stringify([item.connection?.id, item.path])));
              setDeleteItems(targets.filter((item) => {
                if (!item.connection) return true;
                for (let slash = item.path.indexOf("/"); slash >= 0; slash = item.path.indexOf("/", slash + 1)) {
                  if (folders.has(JSON.stringify([item.connection.id, item.path.slice(0, slash)]))) return false;
                }
                return true;
              }));
            }}
          />
          {totalPages > 1 && (
            <nav aria-label="Pagination" className="flex flex-wrap items-center gap-3">
              <Button variant="outline" disabled={page === 1} onClick={() => goToPage(page - 1)}>Previous</Button>
              <span aria-live="polite" className="text-sm">Page {page} of {totalPages}</span>
              <Button variant="outline" disabled={page === totalPages} onClick={() => goToPage(page + 1)}>Next</Button>
            </nav>
          )}
        </div>
      )}
      {versionItem && <FileVersionsDialog item={versionItem} drive={versionItem.storage}
        writable={writableDrives.includes(versionItem.storage)} onClose={() => setVersionItem(undefined)} />}
      {action?.kind === "info" && <FileInfoDialog {...action.item} onClose={() => setAction(undefined)} />}
      {action && action.kind !== "info" && (
        <FileActionDialog
          action={{ ...action.item, kind: action.kind }}
          connectionId={action.item.connection?.id}
          downloadURL={!action.item.connection && drives ? managedFileURL(action.item, "download") : undefined}
          previewURL={!action.item.connection ? managedFileURL(action.item, "preview") : undefined}
          passphrase={action.item.connection && passphrases.current.get(action.item.connection.id)}
          onClose={() => setAction(undefined)}
        />
      )}
      {deleteItems && (
        <DeleteItemsDialog
          items={deleteItems}
          recursive={trash || !drives}
          permanent={trash}
          emptyStorage={emptyStorage}
          removeItem={(item) => item.connection
            ? deleteConnectionItem(item, item.connection.id, passphrases.current.get(item.connection.id))
            : trash ? api.delete(managedFileURL(item, "trash-item"), { params: { directory: item.entry.directory } })
              : api.delete(managedFileURL(item, item.entry.directory ? "directory" : "file"))}
          onClose={() => { setDeleteItems(undefined); setEmptyStorage(undefined); }}
          onDeleted={invalidateInventory}
        />
      )}
      {restoreItems && (
        <DeleteItemsDialog
          items={restoreItems}
          restoring
          removeItem={(item) => item.connection
            ? api.post(`${DIRECT_API}/files/restore-trash`, {
                connectionId: item.connection.id,
                passphrase: passphrases.current.get(item.connection.id),
                path: item.path,
                directory: item.entry.directory,
              })
            : api.post(managedFileURL(item, "trash-item"), undefined, { params: { directory: item.entry.directory } })}
          onClose={() => setRestoreItems(undefined)}
          onDeleted={invalidateInventory}
        />
      )}
    </section>
  );
}

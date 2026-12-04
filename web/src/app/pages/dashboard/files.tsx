import { ArrowUp, ChevronDown, KeyRound, RefreshCw } from "lucide-react";
import { useRef, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { StatusMessage } from "@/components/ui/status";
import { loadManagedInventory, managedItem } from "@/features/dashboard/api/drives";
import { FileInfoDialog, type ItemDetails } from "@/features/dashboard/components/file-info";
import { deleteConnectionItem } from "@/features/dashboard/api/files";
import { DeleteItemsDialog, FileActionDialog } from "@/features/dashboard/components/file-actions";
import { useFileView } from "@/features/dashboard/hooks/file-view";
import { TrashListing } from "@/features/dashboard/components/trash";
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

async function loadItems(drives: readonly string[] | undefined, signal: AbortSignal, trash: boolean): Promise<InventoryItem[]> {
  if (!drives) {
    const { data } = await api.get<(Omit<FileEntry, "name"> & { storage: string; path: string })[]>(`${DIRECT_API}/catalog`, { signal });
    return data.map(({ storage, ...entry }) => inventoryItem(entry, storage));
  }
  const sources = await Promise.all(drives.map(async (drive) => {
    const objects = await loadManagedInventory(drive, signal, trash ? ".Trashes/" : undefined);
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
  const [deleteItems, setDeleteItems] = useState<InventoryItem[]>();
  const [search, setSearch] = useState("");
  const [kind, setKind] = useState("All items");
  const [dateField, setDateField] = useState<"modified" | "created">("modified");
  const [period, setPeriod] = useState("Any date");
  const [order, setOrder] = useState<Order>(orders[0]);
  const [limit, setLimit] = useState(pageSize);
  const listing = useQuery({
    queryKey: ["files-inventory", drives ?? "catalog", trash],
    queryFn: ({ signal }) => loadItems(drives, signal, trash),
    enabled: !trash || drives !== undefined,
  });

  const passphrases = useRef(new Map<string, string>());
  const remote = useQueries({
    queries: connections.map((connection) => ({
      queryKey: ["files-inventory", "connection", connection.id, trash],
      queryFn: async ({ signal }: { signal: AbortSignal }) => {
        const { data } = await api.post<InventoryEntry[]>(
          `${DIRECT_API}/connections/${encodeURIComponent(connection.id)}/inventory`,
          { passphrase: passphrases.current.get(connection.id) ?? "", trash },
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
    ? /^\.Trashes\/\d+\/.+/.test(path)
    : path !== ".Trashes" && !path.startsWith(".Trashes/"));
  const pending = ((!trash || drives !== undefined) && listing.isPending) || remote.some((source) => source.isPending);
  const refreshing = listing.isFetching || remote.some((source) => source.isFetching);
  const failed = listing.isError || remote.some((source) => source.isError);

  const cutoff = Date.now() - (period === "Last 7 days" ? 7 : 30) * 86_400_000;
  const matching = items.filter(({ entry, storage, path, connection }) =>
    (scope === null || (!connection && storage === scope && path.startsWith(`${folder}/`))) &&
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

  const visible = matching.slice(0, limit).map((item) => ({
    ...item,
    id: JSON.stringify([item.connection?.id, item.storage, item.path, item.entry.directory]),
    location: `${item.storage} · ${item.path}`,
    href: item.connection
      ? { pathname: storageFilesURL(item.connection.id), ...folderSearch(item.path, view) }
      : folderURL(item.storage, item.path),
    passphrase: item.connection && passphrases.current.get(item.connection.id),
    canTransfer: Boolean(item.connection || (drives && !item.entry.directory)),
    canPreview: Boolean(item.connection),
    canDelete: Boolean(item.connection || writableDrives.includes(item.storage)),
  }));

  function managedFileURL(item: InventoryItem, action: string) {
    return `${driveURL(item.storage, action)}?${new URLSearchParams({ path: item.path })}`;
  }

  function refreshFiles() {
    if (!trash || drives !== undefined) void listing.refetch();
    for (const source of remote) void source.refetch();
  }

  const connectionErrors = connections.map((connection, index) => {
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

  if (trash) {
    return (
      <TrashListing
        items={items}
        writableDrives={writableDrives}
        pending={pending}
        refreshing={refreshing}
        failed={failed}
        refresh={refreshFiles}
        connectionErrors={connectionErrors}
        remove={async (item) => {
          if (item.connection) {
            await deleteConnectionItem(item, item.connection.id, passphrases.current.get(item.connection.id));
          } else {
            await api.delete(managedFileURL(item, item.entry.directory ? "directory" : "file"));
          }
        }}
        onRemoved={() => queryClient.invalidateQueries({ queryKey: ["files-inventory"] })}
      />
    );
  }

  return (
    <section className="grid gap-5">
      <header className="dashboard-heading flex flex-wrap items-center justify-between gap-3">
        <h1>Files</h1>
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
          <Input type="search" className="min-h-11" value={search} onChange={(event) => { setSearch(event.target.value); setLimit(pageSize); }} />
        </label>
        <label className="grid gap-1.5 text-sm font-medium">
          Kind
          <select className={selectStyle} value={kind} onChange={(event) => { setKind(event.target.value); setLimit(pageSize); }}>
            {["All items", "Files", "Folders"].map((value) => <option key={value}>{value}</option>)}
          </select>
        </label>
        <label className="grid gap-1.5 text-sm font-medium">
          Filter date by
          <select className={selectStyle} value={dateField} onChange={(event) => { setDateField(event.target.value === "created" ? "created" : "modified"); setLimit(pageSize); }}>
            <option value="modified">Date modified</option>
            <option value="created">Date created</option>
          </select>
        </label>
        <label className="grid gap-1.5 text-sm font-medium">
          Date range
          <select className={selectStyle} value={period} onChange={(event) => { setPeriod(event.target.value); setLimit(pageSize); }}>
            {["Any date", "Last 7 days", "Last 30 days"].map((value) => <option key={value}>{value}</option>)}
          </select>
        </label>
        <label className="grid gap-1.5 text-sm font-medium">
          Sort by
          <select className={selectStyle} value={order} onChange={(event) => { setOrder(event.target.value as Order); setLimit(pageSize); }}>
            {orders.map((value) => <option key={value}>{value}</option>)}
          </select>
        </label>
      </div>
      {pending && <StatusMessage loading title="Loading files…" />}
      {listing.isError && <StatusMessage error title={drives ? "Couldn’t load shared drive files" : "Couldn’t load the local catalog"} />}
      {connectionErrors}
      {!pending && !matching.length && (items.length > 0 || !failed) && (
        <StatusMessage title={items.length ? "No matching items" : "No files or folders yet"} />
      )}
      {matching.length > 0 && (
        <div className="grid gap-3">
          <p aria-live="polite" className="text-sm text-muted-foreground">
            {Math.min(limit, matching.length)} of {matching.length} {matching.length === 1 ? "item" : "items"}
          </p>
          <FileListing
            key={JSON.stringify([scope, folder, search, kind, dateField, period])}
            items={visible}
            view={view}
            label="Files and folders"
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
          {matching.length > limit && <Button variant="outline" className="justify-self-start" onClick={() => setLimit(limit + pageSize)}><ChevronDown aria-hidden="true" data-icon="inline-start" /> Load more</Button>}
        </div>
      )}
      {action?.kind === "info" && <FileInfoDialog {...action.item} onClose={() => setAction(undefined)} />}
      {action && action.kind !== "info" && action.item.connection && (
        <FileActionDialog
          action={{ ...action.item, kind: action.kind }}
          connectionId={action.item.connection.id}
          passphrase={passphrases.current.get(action.item.connection.id)}
          onClose={() => setAction(undefined)}
        />
      )}
      {deleteItems && (
        <DeleteItemsDialog
          items={deleteItems}
          recursive={!drives}
          removeItem={(item) => item.connection
            ? deleteConnectionItem(item, item.connection.id, passphrases.current.get(item.connection.id))
            : api.delete(managedFileURL(item, item.entry.directory ? "directory" : "file"))}
          onClose={() => setDeleteItems(undefined)}
          onDeleted={() => queryClient.invalidateQueries({ queryKey: ["files-inventory"] })}
        />
      )}
    </section>
  );
}

import { History, RefreshCw, RotateCcw } from "lucide-react";
import { isAxiosError } from "axios";
import { useId, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { StatusMessage } from "@/components/ui/status";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";
import { api } from "@/lib/axios";
import { driveURL } from "@/utils/urls";
import { formatFileSize, type Selection } from "../lib/files";
import { useModalDialog } from "../hooks/modal-dialog";

type Version = { revision: string; size: number; modified: string; retired: string };

function restoreError(error: unknown) {
  const status = isAxiosError(error) ? error.response?.status : undefined;
  if (status === 409) return "The current file changed. Refresh version history before restoring.";
  if (status === 404) return "This version is no longer available. Refresh version history.";
  if (status === 403) return "You need write access to restore a version.";
  return "Couldn’t restore the version. Refresh version history and try again.";
}

export function FileVersionsDialog({ item, drive, writable, onClose }: {
  item: Selection;
  drive: string;
  writable: boolean;
  onClose: () => void;
}) {
  const titleId = useId();
  const client = useQueryClient();
  const dialog = useModalDialog();
  const [selected, setSelected] = useState<{ version: Version; revision: string }>();
  const { path, entry } = item;
  const queryKey = ["file-versions", drive, path];
  const history = useQuery({
    queryKey: [...queryKey, writable],
    refetchOnMount: "always",
    queryFn: async ({ signal }) => {
      const params = { path };
      const [versions, current] = await Promise.all([
        api.get<Version[]>(driveURL(drive, "versions"), { params, signal }),
        writable ? api.get<{ Revision: string }>(driveURL(drive, "stat"), { params, signal }) : undefined,
      ]);
      return { versions: versions.data, revision: current?.data.Revision };
    },
  });
  const restore = useMutation({
    mutationFn: async ({ version, revision }: { version: string; revision: string }) => {
      await api.post(driveURL(drive, "restore"), undefined, { params: { path, version, revision } });
    },
    onSuccess: async () => {
      await Promise.all([
        client.invalidateQueries({ queryKey }),
        client.invalidateQueries({ queryKey: ["files-inventory"] }),
        client.invalidateQueries({ queryKey: ["managed-directory", drive] }),
      ]);
      toast.add({ title: "Version restored", description: entry.name });
      dialog.current?.close();
    },
  });

  function refresh() {
    setSelected(undefined);
    restore.reset();
    void history.refetch();
  }

  return (
    <dialog
      ref={dialog}
      aria-labelledby={titleId}
      onCancel={(event) => { if (restore.isPending) event.preventDefault(); }}
      onClose={() => { if (!dialog.current?.open) onClose(); }}
      className="fixed inset-0 m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-3xl overflow-auto rounded-xl border bg-card p-5 text-card-foreground shadow-lg backdrop:bg-black/40"
    >
      <div className="grid gap-4">
        <header>
          <h2 id={titleId} className="flex items-center gap-2 text-lg font-semibold">
            <History aria-hidden="true" className="size-5" /> Version history
          </h2>
          <p className="wrap-anywhere text-sm text-muted-foreground">{drive} / {path}</p>
        </header>
        {history.isPending && <StatusMessage loading title="Loading versions…" />}
        {history.isError && <StatusMessage error title="Couldn’t load version history" />}
        {history.isSuccess && history.data.versions.length === 0 && <StatusMessage title="No previous versions available" />}
        {!!history.data?.versions.length && (
          <div className="min-w-0 rounded-lg border">
            <Table aria-label="Previous versions">
              <TableHeader>
                <TableRow>
                  <TableHead scope="col">Date modified</TableHead>
                  <TableHead scope="col">Replaced on</TableHead>
                  <TableHead scope="col">Size</TableHead>
                  {writable && <TableHead scope="col"><span className="sr-only">Actions</span></TableHead>}
                </TableRow>
              </TableHeader>
              <TableBody>
                {history.data.versions.map((version) => (
                  <TableRow key={version.revision}>
                    <TableCell><time dateTime={version.modified}>{new Date(version.modified).toLocaleString()}</time></TableCell>
                    <TableCell><time dateTime={version.retired}>{new Date(version.retired).toLocaleString()}</time></TableCell>
                    <TableCell className="tabular-nums">{formatFileSize(version.size)}</TableCell>
                    {writable && <TableCell className="text-end">
                      <Button variant="outline" size="sm" disabled={!history.data.revision || history.isFetching || history.isError || restore.isPending || restore.isError}
                        onClick={() => {
                          if (history.data.revision) setSelected({ version, revision: history.data.revision });
                        }}>
                        <RotateCcw aria-hidden="true" data-icon="inline-start" /> Restore
                        <span className="sr-only"> version replaced on {new Date(version.retired).toLocaleString()}</span>
                      </Button>
                    </TableCell>}
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
        {selected && (
          <section className="grid gap-2 rounded-lg border p-3" aria-label="Confirm restore">
            <p className="text-sm">Make the version replaced on {new Date(selected.version.retired).toLocaleString()} the current file?</p>
            <div className="flex flex-wrap gap-2">
              <Button variant="outline" disabled={restore.isPending} onClick={() => setSelected(undefined)}>Cancel</Button>
              <Button autoFocus disabled={history.isFetching || history.isError || restore.isPending || restore.isError}
                onClick={() => restore.mutate({ version: selected.version.revision, revision: selected.revision })}>
                <RotateCcw aria-hidden="true" data-icon="inline-start" />
                {restore.isPending ? "Restoring…" : "Restore version"}
              </Button>
            </div>
          </section>
        )}
        {restore.isError && <p role="alert" className="text-sm text-destructive">{restoreError(restore.error)}</p>}
        <footer className="flex flex-wrap justify-end gap-2">
          <Button variant="outline" disabled={history.isFetching || restore.isPending} onClick={refresh}>
            <RefreshCw aria-hidden="true" data-icon="inline-start" /> {history.isError ? "Retry" : "Refresh"}
          </Button>
          <Button variant="outline" disabled={restore.isPending} onClick={() => dialog.current?.close()}>Close</Button>
        </footer>
      </div>
    </dialog>
  );
}

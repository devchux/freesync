import { Check, History, Minus, RefreshCw, X } from "lucide-react";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { StatusMessage } from "@/components/ui/status";
import { api } from "@/lib/axios";
import { driveURL } from "@/utils/urls";

type Policy = { enabled: boolean; maxAgeDays: number; maxVersions: number };
const defaultPolicy = { enabled: true, maxAgeDays: 30, maxVersions: 10 };
const disabledPolicy = { enabled: false, maxAgeDays: 0, maxVersions: 0 };

function DriveHistory({ drive }: { drive: string }) {
  const client = useQueryClient();
  const [confirm, setConfirm] = useState(false);
  const queryKey = ["version-history", drive];
  const url = driveURL(drive, "history");
  const policy = useQuery({
    queryKey,
    queryFn: async ({ signal }) => (await api.get<Policy>(url, { signal })).data,
  });
  const update = useMutation({
    mutationFn: async (next: Policy) => {
      await api.put(url, next);
      return next;
    },
    onSuccess: (next) => {
      client.setQueryData(queryKey, next);
      setConfirm(false);
    },
  });

  return (
    <li className="grid gap-2 px-4 py-3">
      <div className="flex min-h-11 items-center justify-between gap-4">
        <div className="min-w-0">
          <p className="wrap-anywhere font-medium">{drive}</p>
          {policy.data?.enabled && <p className="text-sm text-muted-foreground">Up to {policy.data.maxVersions} versions per file for {policy.data.maxAgeDays} days</p>}
          {policy.data && !policy.data.enabled && <p className="text-sm text-muted-foreground">Off</p>}
        </div>
        {policy.data && (
          <button type="button" role="switch" aria-label={`Version history for ${drive}`} aria-checked={policy.data.enabled}
            disabled={update.isPending} className="group grid min-h-11 min-w-11 shrink-0 place-items-center rounded-lg focus-visible:outline-2 focus-visible:outline-ring disabled:opacity-50"
            onClick={() => policy.data.enabled ? setConfirm(true) : update.mutate(defaultPolicy)}>
            <span className="flex h-6 w-11 items-center rounded-full border border-input bg-muted p-0.5 group-aria-checked:border-primary group-aria-checked:bg-primary">
              <span className="grid size-4 place-items-center rounded-full bg-white text-neutral-700 shadow-sm motion-safe:transition-transform group-aria-checked:translate-x-5">
                {policy.data.enabled ? <Check aria-hidden="true" className="size-3" /> : <Minus aria-hidden="true" className="size-3" />}
              </span>
            </span>
          </button>
        )}
        {policy.isError && <Button variant="outline" onClick={() => void policy.refetch()}><RefreshCw aria-hidden="true" data-icon="inline-start" /> Retry</Button>}
      </div>
      {policy.isPending && <p role="status" className="text-sm text-muted-foreground">Loading setting…</p>}
      {policy.isError && <p role="alert" className="text-sm text-destructive">Couldn’t load the version history setting.</p>}
      {update.isError && !confirm && <p role="alert" className="text-sm text-destructive">Couldn’t save the version history setting.</p>}
      {confirm && (
        <AlertDialog open onOpenChange={(open) => { if (!open && !update.isPending) setConfirm(false); }}>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle className="wrap-anywhere">Turn off version history for {drive}?</AlertDialogTitle>
              <AlertDialogDescription>This permanently removes all saved versions for this drive. Current files stay available.</AlertDialogDescription>
            </AlertDialogHeader>
            {update.isError && <p role="alert" className="text-sm text-destructive">Couldn’t turn off version history. Try again.</p>}
            <AlertDialogFooter>
              <AlertDialogCancel disabled={update.isPending}><X aria-hidden="true" data-icon="inline-start" /> Cancel</AlertDialogCancel>
              <Button variant="destructive" disabled={update.isPending} onClick={() => update.mutate(disabledPolicy)}>
                <History aria-hidden="true" data-icon="inline-start" />
                {update.isPending ? "Turning off…" : "Turn off version history"}
              </Button>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      )}
    </li>
  );
}

export function VersionHistorySettings({ drives }: { drives: string[] }) {
  return (
    <section className="grid max-w-3xl gap-5">
      <header className="dashboard-heading">
        <h1>Settings</h1>
      </header>
      <section aria-labelledby="version-history" className="grid gap-3">
        <div>
          <h2 id="version-history" className="font-semibold">Version history</h2>
          <p className="text-sm text-muted-foreground">When enabled, FreeSync keeps up to 10 previous versions per file for 30 days by default.</p>
        </div>
        {drives.length ? (
          <ul className="divide-y rounded-xl border">
            {drives.map((drive) => <DriveHistory key={drive} drive={drive} />)}
          </ul>
        ) : <StatusMessage title="You don’t own any shared drives" />}
      </section>
    </section>
  );
}

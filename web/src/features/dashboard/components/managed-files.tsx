import { useState } from "react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { StatusMessage } from "@/components/ui/status";
import { driveURL } from "@/utils/urls";
import { loadManagedDirectory } from "../api/drives";

export function ManagedFiles({ drive }: { drive: string }) {
  const [folder, setFolder] = useState("");
  const listing = useInfiniteQuery({
    queryKey: ["managed-directory", drive, folder],
    initialPageParam: "",
    queryFn: ({ signal, pageParam }) => loadManagedDirectory(drive, folder, pageParam, signal),
    getNextPageParam: (page) => page.Next || undefined,
  });
  const entries = listing.data?.pages.flatMap((page) => page.Objects) ?? [];

  return (
    <section className="grid gap-3 rounded-lg border p-4" aria-label={`Files in ${drive}`} aria-busy={listing.isPending}>
      <div className="flex flex-wrap items-center gap-3">
        {folder && <Button variant="outline" onClick={() => setFolder(folder.split("/").slice(0, -1).join("/"))}>Up one level</Button>}
        <p className="min-w-0 flex-1 text-sm font-medium [overflow-wrap:anywhere]" aria-live="polite">{folder || drive}</p>
        <Button variant="outline" onClick={() => void listing.refetch()} disabled={listing.isFetching}>
          {listing.isError ? "Retry" : "Refresh"}
        </Button>
      </div>
      {listing.isPending && <StatusMessage loading title="Loading files…" />}
      {listing.isError && <StatusMessage error title="Couldn’t load files">Select Retry to load this folder again.</StatusMessage>}
      {listing.isSuccess && entries.length === 0 && <StatusMessage title="This folder is empty" />}
      {entries.length > 0 && (
        <ul className="divide-y">
          {entries.map(({ Key }) => {
            const directory = Key.endsWith("/");
            const key = directory ? Key.slice(0, -1) : Key;
            const name = key.split("/").at(-1) ?? key;
            return (
              <li key={Key} className="flex min-h-11 items-center py-1">
                {directory ? (
                  <Button variant="ghost" className="h-auto max-w-full whitespace-normal py-2 text-start [overflow-wrap:anywhere]" onClick={() => setFolder(key)}>
                    {name}<span className="sr-only"> (folder)</span>
                  </Button>
                ) : (
                  <a className="inline-flex min-h-10 min-w-0 items-center px-2 text-sm underline underline-offset-4 [overflow-wrap:anywhere]" href={`${driveURL(drive, "download")}?${new URLSearchParams({ path: key })}`} download={name}>
                    <span>{name}<span className="sr-only"> (download)</span></span>
                  </a>
                )}
              </li>
            );
          })}
        </ul>
      )}
      {listing.hasNextPage && (
        <Button variant="outline" className="justify-self-start" onClick={() => void listing.fetchNextPage()} disabled={listing.isFetching}>
          {listing.isFetchingNextPage ? "Loading…" : "Load more"}
        </Button>
      )}
    </section>
  );
}

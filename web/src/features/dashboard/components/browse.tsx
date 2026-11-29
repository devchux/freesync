import { useId, useState, type FormEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { StatusMessage } from "@/components/ui/status";
import { api } from "@/lib/axios";
import { localError } from "../api/local";
import type { SavedConnection } from "../api/storage";

type Entry = { name: string; directory: boolean; size: number };

export function BrowseConnection({ connection }: { connection: SavedConnection }) {
  const id = useId();
  const [folder, setFolder] = useState("");
  const [passphrase, setPassphrase] = useState<string>();
  const suffix = passphrase === undefined ? "locked" : "ready";
  const listing = useQuery({
    queryKey: ["local", "browse", connection.id, folder, suffix],
    queryFn: async ({ signal }) => (await api.post<Entry[]>("/api/direct/browse", {
      connectionId: connection.id, folder, passphrase: passphrase ?? "",
    }, { signal })).data,
    enabled: connection.provider !== "sftp" || passphrase !== undefined,
    retry: false,
    gcTime: 0,
  });

  function unlock(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setPassphrase(String(new FormData(event.currentTarget).get("passphrase") ?? ""));
  }

  return (
    <div className="mt-4 space-y-3">
      {connection.provider === "sftp" && passphrase === undefined ? (
        <form onSubmit={unlock} className="grid gap-2">
          <Field><FieldLabel htmlFor={id}>SSH key passphrase (if required)</FieldLabel><Input id={id} name="passphrase" type="password" /></Field>
          <Button className="justify-self-start" type="submit">Browse</Button>
        </form>
      ) : (
        <>
          <div className="flex flex-wrap items-center gap-2">
            <span className="break-all text-sm font-medium">{folder || "Root"}</span>
            {folder && <Button variant="outline" onClick={() => setFolder(folder.split("/").slice(0, -1).join("/"))}>Up one folder</Button>}
          </div>
          {listing.isPending && <StatusMessage loading title="Loading folder…" />}
          {listing.isError && <>
            <FieldError>{localError(listing.error, "Couldn’t list this folder. Try again.")}</FieldError>
            <Button variant="outline" onClick={() => connection.provider === "sftp" ? setPassphrase(undefined) : void listing.refetch()}>Retry</Button>
          </>}
          {listing.data?.length === 0 && <p className="text-sm text-muted-foreground">This folder is empty.</p>}
          {listing.data && <ul className="divide-y">
            {listing.data.map((entry) => (
              <li key={entry.name} className="flex flex-wrap items-baseline justify-between gap-2 py-2 text-sm">
                {entry.directory
                  ? <button type="button" className="min-h-8 break-all text-left underline" onClick={() => setFolder(folder ? `${folder}/${entry.name}` : entry.name)}>{entry.name}</button>
                  : <><span className="break-all">{entry.name}</span><span>{entry.size} bytes</span></>}
              </li>
            ))}
          </ul>}
        </>
      )}
    </div>
  );
}

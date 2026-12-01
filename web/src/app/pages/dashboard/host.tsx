import { ArchiveRestore, ChevronDown, Download, ExternalLink, KeyRound, Share2, Unplug } from "lucide-react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Link } from "react-router-dom";
import { Button, buttonVariants } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/select";
import { StatusMessage } from "@/components/ui/status";
import { api } from "@/lib/axios";
import { downloadBlob } from "@/utils/browser";
import { DEFAULT_SHARING_PORT, LOCAL_API, ROUTES } from "@/utils/constants";
import { apiErrorMessage } from "@/utils/errors";
import type { SavedConnection } from "@/features/dashboard/types";

import { useHostStatus } from "@/features/dashboard/hooks/host";

export function HostPage({ connections, restoring = false }: { connections: SavedConnection[]; restoring?: boolean }) {
  const host = useHostStatus();
  const [database, setDatabase] = useState("sqlite");
  const [address, setAddress] = useState("");
  const [connectionId, setConnection] = useState("");
  const connection = connections.find(({ id }) => id === connectionId)?.id ?? connections[0]?.id ?? "";
  const [port, setPort] = useState(DEFAULT_SHARING_PORT);
  const [publicUrl, setPublicUrl] = useState("");
  const setupLoaded = useRef(false);
  const setup = host.data?.setup;
  const [pending, setPending] = useState(false);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const state = host.data?.state;
  const idle = state === "idle" || state === "error";
  const selected = connections.find((item) => item.id === connection);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const values = new FormData(form);
    const settings = {
      connectionId: connection,
      passphrase: String(values.get("passphrase") ?? ""),
      database: { type: database, address: String(values.get("address") ?? "").trim() },
      port: Number(values.get("port") ?? 0),
      publicUrl: String(values.get("publicUrl") ?? "").trim(),
    };
    setError("");
    setMessage("");
    setPending(true);
    try {
      if (restoring) {
        const body = new FormData();
        body.append("settings", JSON.stringify(settings));
        const archive = values.get("archive");
        if (!(archive instanceof File) || !archive.size) {
          setError("Choose a FreeSync backup archive.");
          return;
        }
        body.append("archive", archive);
        await api.post(`${LOCAL_API}/host/restore`, body);
        form.reset();
        setMessage("Backup restored. Enable sharing with the restored storage connection and database.");
      } else {
        await api.post(`${LOCAL_API}/host`, settings);
      }
      await host.refetch();
    } catch (cause) {
      setError(apiErrorMessage(cause, "Couldn’t complete the host operation. Try again."));
    } finally {
      setPending(false);
    }
  }

  async function downloadBackupToken() {
    setError("");
    setMessage("");
    setPending(true);
    try {
      const { data } = await api.post<string>(`${LOCAL_API}/host/backup-token`, undefined, {
        responseType: "text",
      });
      downloadBlob(new Blob([data], { type: "text/plain" }), "freesync-backup-token.txt");
    } catch (cause) {
      setError(apiErrorMessage(cause, "Couldn’t generate the backup token. Try again."));
    } finally {
      setPending(false);
    }
  }

  async function stop() {
    setError("");
    setMessage("");
    try {
      await api.delete(`${LOCAL_API}/host`);
      await host.refetch();
    } catch (cause) {
      setError(apiErrorMessage(cause, "Couldn’t disable sharing. Try again."));
    }
  }

  useEffect(() => {
    if (!setup || setupLoaded.current) return;
    setupLoaded.current = true;
    setConnection(setup.connectionId);
    setDatabase(setup.database.type);
    setAddress(setup.database.address ?? "");
    setPort(String(setup.port));
    setPublicUrl(setup.publicUrl);
  }, [setup]);

  return (
    <section className="grid max-w-2xl gap-6">
      <header className="dashboard-heading">
        <div>
          <h1>{restoring ? "Restore backup" : "Sharing"}</h1>
          <p>{restoring ? "Restore shared drives from a FreeSync backup archive." : "Enable shared drives and manage the address people use to join."}</p>
        </div>
      </header>
      {host.isError && <StatusMessage error title="Couldn’t check sharing status">FreeSync will retry automatically.</StatusMessage>}
      {restoring && state === "running" && (
        <p className="text-sm">Disable sharing on the <Link className="underline" to={ROUTES.sharing}>Sharing page</Link> before restoring a backup.</p>
      )}
      {!restoring && state === "running" && (
        <>
          <section className="grid gap-3 rounded-xl border p-4 sm:p-5">
            <h2 className="text-lg font-semibold">Sharing is enabled</h2>
            {host.data?.publicUrl ? (
              <p className="text-sm">
                Sharing address <a className="break-all underline underline-offset-4" href={host.data.publicUrl}>{host.data.publicUrl}</a>
              </p>
            ) : (
              <p className="text-sm text-muted-foreground">Shared drives are available on this computer. Set up an HTTPS reverse proxy and a sharing address to let people join from elsewhere.</p>
            )}
            <div className="flex flex-wrap gap-3">
              <a href={host.data?.localUrl || host.data?.publicUrl} className={buttonVariants()}><ExternalLink aria-hidden="true" data-icon="inline-start" /> Open shared drives</a>
              <Button type="button" variant="outline" onClick={() => void stop()}><Unplug aria-hidden="true" data-icon="inline-start" /> Disable sharing</Button>
            </div>
          </section>
          <section className="grid gap-3 rounded-xl border p-4 sm:p-5">
            <h2 className="text-lg font-semibold">Backups</h2>
            <p className="text-sm text-muted-foreground">A backup includes every shared drive. For CLI backups, generate a token. Generating a token replaces the previous one.</p>
            <div className="flex flex-wrap gap-3">
              <form action={`${LOCAL_API}/host/backup`} method="post">
                <Button type="submit" variant="outline"><Download aria-hidden="true" data-icon="inline-start" /> Download backup</Button>
              </form>
              <Button type="button" variant="outline" disabled={pending} onClick={() => void downloadBackupToken()}>
                <KeyRound aria-hidden="true" data-icon="inline-start" />
                Generate backup token
              </Button>
            </div>
          </section>
        </>
      )}
      {!state && !host.isError && <StatusMessage loading title="Checking sharing status…" />}
      {state && !idle && state !== "running" && (
        <StatusMessage loading title={state === "starting" ? "Enabling sharing…" : state === "restoring" ? "Restoring backup…" : "Disabling sharing…"} />
      )}
      {state === "error" && <FieldError>{host.data?.error || "Sharing stopped unexpectedly. Check the settings and enable it again."}</FieldError>}
      {idle && connections.length === 0 && (
        <p className="text-sm">First, <Link className="underline" to={`${ROUTES.setup}?next=${restoring ? "restore" : "sharing"}`}>connect storage</Link> for shared drives.</p>
      )}
      {idle && connections.length > 0 && (
        <form className="grid gap-4" onSubmit={submit}>
          {restoring && <p className="text-sm text-muted-foreground">Use an empty bucket, container, or folder and a database with no FreeSync accounts or drives.</p>}
          <fieldset disabled={pending} className="grid min-w-0 gap-4">
            <Field>
              <FieldLabel htmlFor="host-storage">Storage connection</FieldLabel>
              <NativeSelect id="host-storage" value={connection} required onChange={(event) => setConnection(event.target.value)}>
                {connections.map((item) => <NativeSelectOption key={item.id} value={item.id}>{item.name}</NativeSelectOption>)}
              </NativeSelect>
              <Link className="self-start text-sm underline underline-offset-4" to={ROUTES.storage}>Manage storage connections</Link>
            </Field>
            {selected?.provider === "sftp" && <Field>
              <FieldLabel htmlFor="host-secret">SSH key passphrase (if required)</FieldLabel>
              <Input id="host-secret" name="passphrase" type="password" />
            </Field>}
            {restoring ? (
              <Field>
                <FieldLabel htmlFor="host-archive">Backup archive</FieldLabel>
                <Input id="host-archive" name="archive" type="file" accept=".tar,application/x-tar" required />
              </Field>
            ) : (
              <Field>
                <FieldLabel htmlFor="host-public">Sharing address (optional)</FieldLabel>
                <Input id="host-public" name="publicUrl" type="url" value={publicUrl} onChange={(event) => setPublicUrl(event.target.value)} placeholder="https://drives.example.com" />
                <p className="text-sm text-muted-foreground">Enter the HTTPS address of your reverse proxy if people will join from another computer.</p>
              </Field>
            )}
            <details key={restoring ? "restore" : "sharing"} open={restoring || undefined} className="group rounded-lg border px-4"
              onInvalidCapture={(event) => { event.currentTarget.open = true; }}>
              <summary className="flex min-h-11 cursor-pointer list-none items-center justify-between gap-2 py-2.5 text-sm font-medium [&::-webkit-details-marker]:hidden">
                {restoring ? "Database destination" : "Advanced settings"}
                <ChevronDown aria-hidden="true" className="size-4 shrink-0 motion-safe:transition-transform group-open:rotate-180" />
              </summary>
              <div className="grid gap-4 pb-4">
                <Field>
                  <FieldLabel htmlFor="host-database">Database</FieldLabel>
                  <NativeSelect id="host-database" value={database} onChange={(event) => setDatabase(event.target.value)}>
                    <NativeSelectOption value="sqlite">SQLite</NativeSelectOption>
                    <NativeSelectOption value="postgres">PostgreSQL</NativeSelectOption>
                    <NativeSelectOption value="mysql">MySQL</NativeSelectOption>
                  </NativeSelect>
                </Field>
                <Field>
                  <FieldLabel htmlFor="host-address">{database === "sqlite" ? "Database file path" : "Database connection string"}</FieldLabel>
                  <Input id="host-address" name="address" value={address} onChange={(event) => setAddress(event.target.value)} type={database === "sqlite" ? "text" : "password"}
                    required={restoring || (database !== "sqlite" && setup?.database.type !== database)}
                    placeholder={restoring ? undefined : database === "sqlite" ? "Use the default path" : setup?.database.type === database ? "Use the saved connection string" : undefined} />
                </Field>
                {!restoring && (
                  <Field>
                    <FieldLabel htmlFor="host-port">Local port</FieldLabel>
                    <Input id="host-port" name="port" type="number" min={0} max={65535} value={port} onChange={(event) => setPort(event.target.value)} required />
                  </Field>
                )}
              </div>
            </details>
            <Button className="justify-self-start" type="submit">{restoring ? <ArchiveRestore aria-hidden="true" data-icon="inline-start" /> : <Share2 aria-hidden="true" data-icon="inline-start" />} {restoring ? "Restore backup" : "Enable sharing"}</Button>
          </fieldset>
        </form>
      )}
      {pending && <p role="status" className="mt-4 text-sm">Working…</p>}
      {message && <p role="status" className="mt-4 text-sm">{message} <Link className="underline" to={ROUTES.sharing}>Open Sharing</Link></p>}
      {error && <FieldError className="mt-4">{error}</FieldError>}
    </section>
  );
}

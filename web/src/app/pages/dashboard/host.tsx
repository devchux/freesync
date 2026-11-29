import { useEffect, useRef, useState, type FormEvent } from "react";
import { Link } from "react-router-dom";
import { Button, buttonVariants } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/select";
import { StatusMessage } from "@/components/ui/status";
import { api } from "@/lib/axios";
import { localAPI, localError } from "@/features/dashboard/api/local";
import type { SavedConnection } from "@/features/dashboard/api/storage";

import { useHostStatus } from "@/features/dashboard/hooks/host";

export function HostPage({ connections }: { connections: SavedConnection[] }) {
  const host = useHostStatus();
  const [restoring, setRestoring] = useState(false);
  const [database, setDatabase] = useState("sqlite");
  const [address, setAddress] = useState("");
  const [connection, setConnection] = useState(connections[0]?.id ?? "");
  const [port, setPort] = useState("8484");
  const [publicUrl, setPublicUrl] = useState("");
  const setupLoaded = useRef(false);
  const setup = host.data?.setup;
  useEffect(() => {
    if (!setup || setupLoaded.current) return;
    setupLoaded.current = true;
    if (connections.some(({ id }) => id === setup.connectionId)) setConnection(setup.connectionId);
    setDatabase(setup.database.type);
    setAddress(setup.database.address ?? "");
    setPort(String(setup.port));
    setPublicUrl(setup.publicUrl);
  }, [connections, setup]);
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
        await api.post(`${localAPI}/host/restore`, body);
        setRestoring(false);
        setMessage("Backup restored. Enable sharing with the restored storage connection and database.");
      } else {
        await api.post(`${localAPI}/host`, settings);
      }
      await host.refetch();
    } catch (cause) {
      setError(localError(cause, "Couldn’t complete the host operation. Try again."));
    } finally {
      setPending(false);
    }
  }

  async function downloadBackupToken() {
    setError("");
    setMessage("");
    setPending(true);
    try {
      const { data } = await api.post<string>(`${localAPI}/host/backup-token`, undefined, {
        responseType: "text",
      });
      const url = URL.createObjectURL(new Blob([data], { type: "text/plain" }));
      const download = document.createElement("a");
      download.href = url;
      download.download = "freesync-backup-token.txt";
      download.click();
      window.setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch (cause) {
      setError(localError(cause, "Couldn’t generate the backup token. Try again."));
    } finally {
      setPending(false);
    }
  }

  async function stop() {
    setError("");
    setMessage("");
    try {
      await api.delete(`${localAPI}/host`);
      await host.refetch();
    } catch (cause) {
      setError(localError(cause, "Couldn’t disable sharing. Try again."));
    }
  }

  return (
    <section className="grid max-w-2xl gap-6">
      <header className="dashboard-heading">
        <div>
          <h1>Sharing</h1>
          <p>Enable shared drives and manage the address people use to join.</p>
        </div>
      </header>
      {host.isError && <StatusMessage error title="Couldn’t check sharing status">FreeSync will retry automatically.</StatusMessage>}
      {state === "running" && (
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
              <a href={host.data?.localUrl || host.data?.publicUrl} className={buttonVariants()}>Open shared drives</a>
              <Button type="button" variant="outline" onClick={() => void stop()}>Disable sharing</Button>
            </div>
          </section>
          <section className="grid gap-3 rounded-xl border p-4 sm:p-5">
            <h2 className="text-lg font-semibold">Backups</h2>
            <p className="text-sm text-muted-foreground">A backup includes every shared drive. For CLI backups, generate a token. Generating a token replaces the previous one.</p>
            <div className="flex flex-wrap gap-3">
              <form action={`${localAPI}/host/backup`} method="post">
                <Button type="submit" variant="outline">Download backup</Button>
              </form>
              <Button type="button" variant="outline" disabled={pending} onClick={() => void downloadBackupToken()}>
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
        <p className="text-sm">First, <Link className="underline" to="/setup?next=sharing">connect storage</Link> for shared drives.</p>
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
              <Link className="self-start text-sm underline underline-offset-4" to="/connections">Manage storage connections</Link>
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
            <details key={restoring ? "restore" : "sharing"} open={restoring || undefined} className="rounded-lg border px-4"
              onInvalidCapture={(event) => { event.currentTarget.open = true; }}>
              <summary className="min-h-11 cursor-pointer py-2.5 text-sm font-medium">
                {restoring ? "Database destination" : "Advanced settings"}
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
            <div className="flex flex-wrap gap-3">
              <Button type="submit">{restoring ? "Restore backup" : "Enable sharing"}</Button>
              <Button type="button" variant="ghost" onClick={() => {
                setRestoring(!restoring);
                setError("");
                setMessage("");
              }}>{restoring ? "Cancel restore" : "Restore a backup"}</Button>
            </div>
          </fieldset>
        </form>
      )}
      {pending && <p role="status" className="mt-4 text-sm">Working…</p>}
      {message && <p role="status" className="mt-4 text-sm">{message}</p>}
      {error && <FieldError className="mt-4">{error}</FieldError>}
    </section>
  );
}

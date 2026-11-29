import { useState, type FormEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { OnboardingLayout } from "@/app/layouts/onboarding";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/select";
import { StatusMessage } from "@/components/ui/status";
import { api } from "@/lib/axios";
import { localAPI, localError } from "@/features/dashboard/api/local";
import type { SavedConnection } from "@/features/dashboard/api/storage";

type HostStatus = { state: string; localUrl?: string; publicUrl?: string };

export function HostPage({ connections }: { connections: SavedConnection[] }) {
  const host = useQuery({
    queryKey: ["local", "host"],
    queryFn: async ({ signal }) => (await api.get<HostStatus>(`${localAPI}/host`, { signal })).data,
    refetchInterval: 1500,
  });
  const [restoring, setRestoring] = useState(false);
  const [database, setDatabase] = useState("sqlite");
  const [address, setAddress] = useState("");
  const [connection, setConnection] = useState(connections[0]?.id ?? "");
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
    const action = (event.nativeEvent as SubmitEvent).submitter?.getAttribute("value");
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
        setMessage("Backup restored. Start the server with the restored storage connection and database.");
      } else if (action === "test") {
        await api.post(`${localAPI}/host/test`, settings);
        setMessage("Storage and database are accessible.");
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
      setError(localError(cause, "Couldn’t stop the server. Try again."));
    }
  }

  return (
    <OnboardingLayout>
      <h1 className="text-3xl font-semibold tracking-tight">Host a FreeSync server</h1>
      <p className="mb-8 mt-2 text-sm text-muted-foreground">Run shared drives on this computer using a dedicated storage connection.</p>
      {host.isError && <StatusMessage error title="Couldn’t check the server">FreeSync will retry automatically.</StatusMessage>}
      {state === "running" && (
        <div className="grid gap-4">
          <StatusMessage title="Server running" />
          <p className="text-sm">Local address <a className="break-all underline" href={host.data?.localUrl}>{host.data?.localUrl}</a></p>
          {host.data?.publicUrl
            ? <p className="text-sm">Join address <a className="break-all underline" href={host.data?.publicUrl}>{host.data?.publicUrl}</a></p>
            : <p className="text-sm text-muted-foreground">To let people on other computers join, put the server behind an HTTPS reverse proxy.</p>}
          <p className="text-sm text-muted-foreground">To back up from the CLI, download a token and save it securely. Generating a token replaces the previous one.</p>
          <div className="flex flex-wrap gap-3">
            <Button type="button" variant="outline" disabled={pending} onClick={() => void downloadBackupToken()}>
              Generate backup token
            </Button>
            <form action={`${localAPI}/host/backup`} method="post">
              <Button type="submit" variant="outline">Download backup</Button>
            </form>
            <Button type="button" variant="outline" onClick={() => void stop()}>Stop server</Button>
          </div>
        </div>
      )}
      {!state && !host.isError && <StatusMessage loading title="Checking server status…" />}
      {state && !idle && state !== "running" && <StatusMessage loading title={`Server ${state}…`} />}
      {state === "error" && <FieldError>The server stopped unexpectedly. Check the settings and start it again.</FieldError>}
      {idle && connections.length === 0 && (
        <p className="text-sm">First, <Link className="underline" to="/setup?next=host">connect storage</Link> for the server.</p>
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
              <Link className="self-start text-sm underline underline-offset-4" to="/settings">Add a storage connection in Settings</Link>
            </Field>
            {selected?.provider === "sftp" && <Field>
              <FieldLabel htmlFor="host-secret">SSH key passphrase (if required)</FieldLabel>
              <Input id="host-secret" name="passphrase" type="password" />
            </Field>}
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
                required={restoring || database !== "sqlite"} placeholder={database === "sqlite" && !restoring ? "Use the default path" : undefined} />
            </Field>
            {restoring ? (
              <Field>
                <FieldLabel htmlFor="host-archive">Backup archive</FieldLabel>
                <Input id="host-archive" name="archive" type="file" accept=".tar,application/x-tar" required />
              </Field>
            ) : (
              <>
                <Field>
                  <FieldLabel htmlFor="host-port">Local port</FieldLabel>
                  <Input id="host-port" name="port" type="number" min={0} max={65535} defaultValue={8484} required />
                </Field>
                <Field>
                  <FieldLabel htmlFor="host-public">HTTPS reverse-proxy address (optional)</FieldLabel>
                  <Input id="host-public" name="publicUrl" type="url" placeholder="https://drives.example.com" />
                </Field>
              </>
            )}
            <div className="flex flex-wrap gap-3">
              {restoring ? <Button type="submit">Restore backup</Button> : (
                <>
                  <Button type="submit" value="start">Start server</Button>
                  <Button type="submit" value="test" variant="outline">Test settings</Button>
                </>
              )}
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
      <Link className="mt-6 inline-block text-sm underline" to="/welcome">Back to welcome</Link>
    </OnboardingLayout>
  );
}

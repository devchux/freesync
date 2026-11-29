import { useEffect, useRef, useState, type FormEvent } from "react";
import { Link, useLocation, useSearchParams } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { StatusMessage } from "@/components/ui/status";
import { api } from "@/lib/axios";
import { localAPI, localError } from "@/features/dashboard/api/local";
import { MountRequirements } from "@/features/dashboard/components/requirements";
import { useMountStatus } from "@/features/dashboard/hooks/storage";

export function SharedMountPage() {
  const [params] = useSearchParams();
  const server = params.get("server") ?? "";
  const status = useMountStatus();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const busy = status.data?.state === "starting" || status.data?.state === "mounted";

  const { hash } = useLocation();
  const completed = useRef("");
  const refresh = status.refetch;

  useEffect(() => {
    const result = new URLSearchParams(hash.slice(1));
    const code = result.get("code");
    const state = result.get("state");
    if (!code || !state || completed.current === state) return;
    completed.current = state;
    window.history.replaceState(window.history.state, "", window.location.pathname + window.location.search);
    setPending(true);
    api.post(`${localAPI}/mount/complete`, { code, state })
      .then(() => refresh())
      .catch((cause) => setError(localError(cause, "Couldn’t mount the drive. Start again.")))
      .finally(() => setPending(false));
  }, [hash, refresh]);

  async function mount(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const values = new FormData(event.currentTarget);
    setPending(true);
    setError("");
    try {
      const { data } = await api.post<{ url: string }>(`${localAPI}/mount/authorize`, {
        server: String(values.get("server") ?? "").trim(),
        drive: String(values.get("drive") ?? "").trim(),
        writable: values.has("writable"),
      });
      window.location.assign(data.url);
    } catch (cause) {
      setError(localError(cause, "Couldn’t start mount authorization. Try again."));
      setPending(false);
    }
  }

  return (
    <section className="max-w-lg space-y-4">
      <header className="dashboard-heading">
        <h1>Mount a shared drive</h1>
      </header>
      {status.data?.supported === false ? <MountRequirements platform={status.data.platform} /> :
        <p className="text-sm text-muted-foreground">Authorize the mount on the FreeSync server. If you’re already signed in there, you can use that session.</p>}
      {status.data?.state === "mounted" && <StatusMessage title="Drive mounted">
        Open <code className="break-all">{status.data.location}</code> in your file manager.
      </StatusMessage>}
      {status.data?.state === "starting" && <StatusMessage loading title="Mounting…" />}
      {status.data?.state === "error" && <StatusMessage error title="Couldn’t mount the drive">Check the FreeSync terminal for details, then try again.</StatusMessage>}
      {status.isError && <StatusMessage error title="Couldn’t check mount status">FreeSync will retry automatically.</StatusMessage>}
      <form onSubmit={mount}>
        <fieldset disabled={pending || busy || !status.data?.supported || status.isError} className="grid min-w-0 gap-4">
          <Field><FieldLabel htmlFor="mount-server">Server address</FieldLabel><Input id="mount-server" name="server" type="url" defaultValue={server} required /></Field>
          <Field><FieldLabel htmlFor="mount-drive">Drive name</FieldLabel><Input id="mount-drive" name="drive" defaultValue={params.get("drive") ?? ""} required /></Field>
          <label className="flex items-center gap-2 text-sm"><input type="checkbox" name="writable" /> Allow editing from this computer</label>
          <Button className="justify-self-start" type="submit">{pending ? "Connecting…" : "Continue to authorization"}</Button>
        </fieldset>
      </form>
      {error && <FieldError>{error}</FieldError>}
      <p className="text-sm text-muted-foreground">
        To view your drives and invitations, <Link to="/server?from=mount" className="text-foreground underline underline-offset-4">open a FreeSync server</Link>.
      </p>
      <p className="text-sm text-muted-foreground">
        To share drives from this computer, <Link to="/settings/sharing" className="text-foreground underline underline-offset-4">set up sharing</Link>.
      </p>
    </section>
  );
}

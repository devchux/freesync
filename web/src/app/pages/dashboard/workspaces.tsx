import { useState, type FormEvent } from "react";
import { Link } from "react-router-dom";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { useHostStatus } from "@/features/dashboard/hooks/host";

const recentKey = "freesync.recent-servers";

function serverAddress(value: string) {
  const url = new URL(value);
  const loopback = ["localhost", "127.0.0.1", "[::1]"].includes(url.hostname);
  if ((url.protocol !== "https:" && !(loopback && url.protocol === "http:")) || url.username || url.password) {
    throw new Error("Invalid server address");
  }
  return url;
}

function recentServers(): string[] {
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(recentKey) ?? "[]");
    if (!Array.isArray(saved)) return [];
    return saved.filter((address): address is string => {
      if (typeof address !== "string") return false;
      try { return serverAddress(address).origin === address; } catch { return false; }
    }).slice(0, 5);
  } catch { return []; }
}

export function SharedWorkspacesPage({ onboarding = false }: { onboarding?: boolean }) {
  const host = useHostStatus();
  const [recent, setRecent] = useState(recentServers);
  const [error, setError] = useState("");
  const local = host.data?.state === "running" ? host.data.localUrl : undefined;

  function remember(origin: string) {
    const next = [origin, ...recent.filter((saved) => saved !== origin)].slice(0, 5);
    setRecent(next);
    try { localStorage.setItem(recentKey, JSON.stringify(next)); } catch { /* Opening a server still works. */ }
  }

  function openServer(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const address = String(new FormData(event.currentTarget).get("address") ?? "").trim();
    try {
      const url = serverAddress(address);
      remember(url.origin);
      window.location.assign(url.href);
    } catch {
      setError("Enter an HTTPS server address. Use HTTP only for a server on this computer.");
    }
  }

  return (
    <section className="grid w-full max-w-2xl gap-5">
      <header className="dashboard-heading">
        <div>
          <h1>{onboarding ? "Join a workspace" : "Shared drives"}</h1>
          <p>Open a FreeSync server to find your drives and invitations.</p>
        </div>
      </header>
      <Card>
        <CardHeader><CardTitle><h2>Open a server</h2></CardTitle></CardHeader>
        <CardContent>
          <form onSubmit={openServer} className="grid gap-3">
            <Field data-invalid={Boolean(error)}>
              <FieldLabel htmlFor="server-address">Server address or invite link</FieldLabel>
              <Input id="server-address" name="address" autoComplete="url" inputMode="url" placeholder="https://drives.example.com" required
                onChange={() => setError("")} aria-invalid={Boolean(error)} aria-describedby={error ? "server-address-error" : undefined} />
              {error && <FieldError id="server-address-error">{error}</FieldError>}
            </Field>
            <Button className="justify-self-start" type="submit">Open server</Button>
          </form>
        </CardContent>
      </Card>
      {!onboarding && (
        <>
          {local && (
            <Card>
              <CardHeader><CardTitle><h2>Hosted on this computer</h2></CardTitle></CardHeader>
              <CardContent><a href={local} className={buttonVariants({ variant: "outline" })}>Open shared drives</a></CardContent>
            </Card>
          )}
          {recent.length > 0 && (
            <Card>
              <CardHeader><CardTitle><h2>Recent servers</h2></CardTitle></CardHeader>
              <CardContent>
                <ul className="grid gap-2">{recent.map((address) => (
                  <li key={address}><a className="break-all underline underline-offset-4" href={address}>{address}</a></li>
                ))}</ul>
              </CardContent>
            </Card>
          )}
          <div className="flex flex-wrap gap-x-5 gap-y-2 text-sm">
            <Link className="underline underline-offset-4" to="/mount">Enter a drive manually</Link>
            {!local && <Link className="underline underline-offset-4" to="/settings/sharing">Set up sharing</Link>}
          </div>
        </>
      )}
    </section>
  );
}

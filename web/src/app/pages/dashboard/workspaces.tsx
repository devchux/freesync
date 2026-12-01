import { ExternalLink, Server } from "lucide-react";
import { ROUTES } from "@/utils/constants";
import { loadRecentServers, rememberRecentServer } from "@/utils/browser";
import { parseServerAddress } from "@/utils/urls";
import { useState, type FormEvent } from "react";
import { Link } from "react-router-dom";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { useHostStatus } from "@/features/dashboard/hooks/host";

export function SharedWorkspacesPage({
  onboarding = false,
  openServerPage = false,
}: {
  onboarding?: boolean;
  openServerPage?: boolean;
}) {
  const host = useHostStatus();
  const [recent, setRecent] = useState(loadRecentServers);
  const [error, setError] = useState("");
  const local = host.data?.state === "running" ? host.data.localUrl : undefined;

  function openServer(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const address = String(
      new FormData(event.currentTarget).get("address") ?? "",
    ).trim();
    try {
      const url = parseServerAddress(address);
      setRecent(rememberRecentServer(url.origin, recent));
      window.location.assign(url.href);
    } catch {
      setError(
        "Enter an HTTPS server address. Use HTTP only for a server on this computer.",
      );
    }
  }

  return (
    <section className="grid w-full max-w-2xl gap-5">
      <header className="dashboard-heading">
        <div>
          <h1>
            {onboarding
              ? "Join a workspace"
              : openServerPage
                ? "Open server"
                : "Shared drives"}
          </h1>
          <p>Open a FreeSync server to find your drives and invitations.</p>
        </div>
      </header>
      <Card>
        <CardContent>
          <form onSubmit={openServer} className="grid gap-3">
            <Field data-invalid={Boolean(error)}>
              <FieldLabel htmlFor="server-address">
                Server address or invite link
              </FieldLabel>
              <Input
                id="server-address"
                name="address"
                autoComplete="url"
                inputMode="url"
                placeholder="https://drives.example.com"
                required
                onChange={() => setError("")}
                aria-invalid={Boolean(error)}
                aria-describedby={error ? "server-address-error" : undefined}
              />
              {error && (
                <FieldError id="server-address-error">{error}</FieldError>
              )}
            </Field>
            <Button className="justify-self-start" type="submit">
              <Server aria-hidden="true" data-icon="inline-start" />
              Open server
            </Button>
          </form>
        </CardContent>
      </Card>
      {!onboarding && (
        <>
          {local && (
            <Card>
              <CardHeader>
                <CardTitle>
                  <h2>Hosted on this computer</h2>
                </CardTitle>
              </CardHeader>
              <CardContent>
                <a
                  href={local}
                  className={buttonVariants({ variant: "outline" })}
                >
                  <ExternalLink aria-hidden="true" data-icon="inline-start" />
                  Open shared drives
                </a>
              </CardContent>
            </Card>
          )}
          {recent.length > 0 && (
            <Card>
              <CardHeader>
                <CardTitle>
                  <h2>Recent servers</h2>
                </CardTitle>
              </CardHeader>
              <CardContent>
                <ul className="grid gap-2">
                  {recent.map((address) => (
                    <li key={address}>
                      <a
                        className="break-all underline underline-offset-4"
                        href={address}
                      >
                        {address}
                      </a>
                    </li>
                  ))}
                </ul>
              </CardContent>
            </Card>
          )}
        </>
      )}
    </section>
  );
}

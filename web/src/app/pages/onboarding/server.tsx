import { useState, type FormEvent } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { OnboardingLayout } from "@/app/layouts/onboarding";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";

export function ServerPage() {
  const [error, setError] = useState("");
  const [params] = useSearchParams();
  const fromMount = params.get("from") === "mount";

  function openServer(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const address = String(new FormData(event.currentTarget).get("address") ?? "").trim();
    let server: URL;
    try {
      server = new URL(address);
      if (!["https:", "http:"].includes(server.protocol) || server.username || server.password) {
        throw new Error("Invalid server address");
      }
    } catch {
      setError("Enter a server address starting with https:// or http://.");
      return;
    }
    window.location.assign(server.href);
  }

  return (
    <OnboardingLayout>
      <h1 className="text-3xl font-semibold tracking-tight">Open a FreeSync server</h1>
      <p className="mb-8 mt-2 text-sm text-muted-foreground">
        Enter the address from your invitation or ask the person who runs the server.
      </p>
      <form onSubmit={openServer} className="flex flex-col gap-4">
        <Field data-invalid={Boolean(error)}>
          <FieldLabel htmlFor="server-address">Server address</FieldLabel>
          <Input id="server-address" name="address" inputMode="url" autoComplete="url"
            placeholder="https://drives.example.com" required onChange={() => setError("")}
            aria-invalid={Boolean(error)} aria-describedby={error ? "server-address-error" : undefined} />
          {error && <FieldError id="server-address-error">{error}</FieldError>}
        </Field>
        <Button className="min-h-11 self-start" type="submit">Open server</Button>
      </form>
      <Link to={fromMount ? "/mount" : "/welcome"} className="mt-6 inline-block text-sm underline underline-offset-4">
        {fromMount ? "Back to Mount shared drive" : "Back to welcome"}
      </Link>
    </OnboardingLayout>
  );
}

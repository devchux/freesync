import { ShieldCheck } from "lucide-react";
import { ROUTES } from "@/utils/constants";
import { AUTH_API } from "@/utils/constants";
import { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { OnboardingLayout } from "@/app/layouts/onboarding";
import { Button } from "@/components/ui/button";
import { FieldError } from "@/components/ui/field";
import { SignInForm } from "@/features/auth";
import { api } from "@/lib/axios";
import { rememberLocalDashboard } from "@/utils/urls";

export function AuthorizeMountPage({ signedIn, onSignIn }: { signedIn: boolean; onSignIn: () => void }) {
  const [params] = useSearchParams();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const drive = params.get("drive") ?? "";
  const challenge = params.get("challenge") ?? "";
  const state = params.get("state") ?? "";
  const writable = params.get("write") === "true";
  const callback = URL.canParse(params.get("callback") ?? "") ? new URL(params.get("callback")!) : null;
  const valid = drive && /^[0-9a-f]{64}$/.test(challenge) && state && callback?.protocol === "http:" &&
    callback.hostname === "127.0.0.1" && callback.pathname === ROUTES.mountDrive &&
    !callback.username && !callback.password && !callback.search && !callback.hash;

  async function approve() {
    if (!valid || !callback) return;
    setPending(true);
    setError("");
    try {
      const { data } = await api.post<{ code: string }>(`${AUTH_API}/mount/approve`, { drive, challenge, writable });
      rememberLocalDashboard(callback);
      callback.hash = new URLSearchParams({ code: data.code, state }).toString();
      window.location.replace(callback.href);
    } catch {
      setError("Couldn’t authorize the mount. Check your drive access and try again.");
      setPending(false);
    }
  }

  return (
    <OnboardingLayout>
      <h1 className="text-3xl font-semibold tracking-tight">Authorize a local mount</h1>
      {!valid ? <FieldError className="mt-4">This request is invalid. Start again from the local FreeSync dashboard.</FieldError> : (
        <div className="mt-4 grid gap-4">
          <p className="break-words text-sm text-muted-foreground">
            {signedIn ? <>Allow FreeSync on this computer to mount <strong>{drive}</strong> {writable ? "with editing enabled" : "in read-only mode"}?</> :
              <>Sign in to authorize a mount for <strong>{drive}</strong>.</>}
          </p>
          {signedIn ? (
            <Button className="min-h-11 justify-self-start" disabled={pending} onClick={() => void approve()}>
              <ShieldCheck aria-hidden="true" data-icon="inline-start" />
              {pending ? "Authorizing…" : "Authorize mount"}
            </Button>
          ) : <SignInForm onSuccess={onSignIn} />}
          {error && <FieldError>{error}</FieldError>}
        </div>
      )}
    </OnboardingLayout>
  );
}

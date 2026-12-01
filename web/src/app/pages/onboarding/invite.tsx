import { Check, Repeat2 } from "lucide-react";
import { ROUTES } from "@/utils/constants";
import { useState } from "react";
import { Link, useLocation, useNavigate, useParams } from "react-router-dom";
import { isAxiosError } from "axios";
import { OnboardingLayout } from "@/app/layouts/onboarding";
import { Button } from "@/components/ui/button";
import { FieldError } from "@/components/ui/field";
import { SignInForm } from "@/features/auth";
import { useSignOut } from "@/features/auth";
import { claimInviteLink } from "@/features/dashboard/api/drives";
import { useManagedDrives } from "@/features/dashboard/hooks/drives";

export function InvitePage() {
  const { drive = "" } = useParams();
  const { hash, pathname } = useLocation();
  const token = new URLSearchParams(hash.slice(1)).get("token") ?? "";
  const navigate = useNavigate();
  const { inventory, refresh, markSignedOut } = useManagedDrives();
  const { mutateAsync: signOut } = useSignOut();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");

  async function accept() {
    setPending(true);
    setError("");
    try {
      await claimInviteLink(drive, token);
      void refresh();
      navigate("/", { replace: true, state: { drive } });
    } catch (cause) {
      setError(isAxiosError(cause) && [400, 403, 404].includes(cause.response?.status ?? 0)
        ? "Use the account that was invited, or ask the drive owner for a new link."
        : "Couldn’t accept the invitation. Try again.");
    } finally {
      setPending(false);
    }
  }

  async function switchAccount() {
    setPending(true);
    setError("");
    try {
      await signOut();
      await markSignedOut();
    } catch {
      setError("Couldn’t sign out. Try again.");
    } finally {
      setPending(false);
    }
  }

  return (
    <OnboardingLayout>
      <h1 className="mb-4 break-words text-3xl font-semibold tracking-tight">Join {drive}</h1>
      {!token ? <FieldError>Ask the drive owner to send you a new invitation link.</FieldError> :
        inventory.state === "signed-out" ? (
          <div className="grid gap-4">
            <p className="text-sm text-muted-foreground">Sign in with the email address the drive owner invited.</p>
            <SignInForm onSuccess={() => void refresh()} />
            <Link to={ROUTES.signup} state={{ returnTo: pathname + hash }} className="text-sm underline underline-offset-4">Create an account</Link>
          </div>
        ) : (
          <div className="grid gap-4">
            <p className="text-sm text-muted-foreground">Accept the invitation to add this drive to your workspace.</p>
            <div className="flex flex-wrap gap-2">
              <Button disabled={pending} onClick={() => void accept()}><Check aria-hidden="true" data-icon="inline-start" /> Accept invitation</Button>
              <Button disabled={pending} variant="outline" onClick={() => void switchAccount()}><Repeat2 aria-hidden="true" data-icon="inline-start" /> Switch account</Button>
            </div>
          </div>
        )}
      {error && <FieldError className="mt-4">{error}</FieldError>}
    </OnboardingLayout>
  );
}

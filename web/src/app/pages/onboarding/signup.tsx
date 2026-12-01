import { UserPlus } from "lucide-react";
import { AUTH_API, FULL_NAME_MAX_BYTES, PASSWORD_MAX_BYTES, PASSWORD_MIN_BYTES, ROUTES } from "@/utils/constants";
import { useState, type FormEvent } from "react";
import { Link, useLocation, useNavigate } from "react-router-dom";
import { isAxiosError } from "axios";
import { OnboardingLayout } from "@/app/layouts/onboarding";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { toast } from "@/components/ui/toast";
import { api } from "@/lib/axios";

export function SignupPage() {
  const navigate = useNavigate();
  const location = useLocation();
  const requested = location.state?.returnTo;
  const returnTo = typeof requested === "string" && requested.startsWith(`${ROUTES.invite}/`) ? requested : ROUTES.login;
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    const fullName = String(form.get("fullName") ?? "").trim();
    const email = String(form.get("email") ?? "").trim();
    const password = String(form.get("password") ?? "");
    const encoder = new TextEncoder();
    if (!fullName || encoder.encode(fullName).length > FULL_NAME_MAX_BYTES) {
      setError(`Enter a full name of up to ${FULL_NAME_MAX_BYTES} bytes.`);
      return;
    }
    const length = encoder.encode(password).length;
    if (length < PASSWORD_MIN_BYTES || length > PASSWORD_MAX_BYTES) {
      setError(`Use a password between ${PASSWORD_MIN_BYTES} and ${PASSWORD_MAX_BYTES} bytes.`);
      return;
    }
    setError("");
    setPending(true);
    try {
      await api.post(`${AUTH_API}/signup`, { fullName, email, password });
      toast.add({ title: "Account created. Sign in to continue." });
      navigate(returnTo, { replace: true });
    } catch (cause) {
      const status = isAxiosError(cause) ? cause.response?.status : undefined;
      if (status === 409) {
        setError("An account already uses this email. Sign in or use a different address.");
      } else if (status === 400) {
        setError("Check your name, email, and password, then try again.");
      } else {
        setError("Couldn’t create your account. Try again in a moment.");
      }
    } finally {
      setPending(false);
    }
  }

  return (
    <OnboardingLayout>
      <h1 className="mb-8 text-3xl font-semibold tracking-tight">Create your FreeSync account</h1>
      <form onSubmit={submit}>
        <fieldset disabled={pending} className="flex min-w-0 max-w-sm flex-col gap-4">
          <Field>
            <FieldLabel htmlFor="signup-name">Full name</FieldLabel>
            <Input id="signup-name" name="fullName" autoComplete="name" required />
          </Field>
          <Field>
            <FieldLabel htmlFor="signup-email">Email</FieldLabel>
            <Input id="signup-email" name="email" type="email" autoComplete="username" required />
          </Field>
          <Field>
            <FieldLabel htmlFor="signup-password">Password</FieldLabel>
            <Input id="signup-password" name="password" type="password" autoComplete="new-password" required />
          </Field>
          {error && <FieldError>{error}</FieldError>}
          <Button className="self-start" type="submit"><UserPlus aria-hidden="true" data-icon="inline-start" /> {pending ? "Creating account…" : "Sign up"}</Button>
        </fieldset>
      </form>
      <p className="mt-6 text-sm text-muted-foreground">
        Already have an account? <Link to={returnTo} className="text-foreground underline">Sign in</Link>
      </p>
    </OnboardingLayout>
  );
}

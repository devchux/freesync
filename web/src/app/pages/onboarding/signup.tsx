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
  const returnTo = typeof requested === "string" && requested.startsWith("/invite/") ? requested : "/login";
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    const fullName = String(form.get("fullName") ?? "").trim();
    const email = String(form.get("email") ?? "").trim();
    const password = String(form.get("password") ?? "");
    if (!fullName || new TextEncoder().encode(fullName).length > 255) {
      setError("Enter a full name of up to 255 bytes.");
      return;
    }
    const length = new TextEncoder().encode(password).length;
    if (length < 12 || length > 72) {
      setError("Use a password between 12 and 72 bytes.");
      return;
    }
    setError("");
    setPending(true);
    try {
      await api.post("/auth/signup", { fullName, email, password });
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
          <Button className="self-start" type="submit">{pending ? "Creating account…" : "Sign up"}</Button>
        </fieldset>
      </form>
      <p className="mt-6 text-sm text-muted-foreground">
        Already have an account? <Link to={returnTo} className="text-foreground underline">Sign in</Link>
      </p>
    </OnboardingLayout>
  );
}

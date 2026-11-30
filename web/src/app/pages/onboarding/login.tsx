import { ROUTES } from "@/utils/constants";
import { Link } from "react-router-dom";
import { OnboardingLayout } from "@/app/layouts/onboarding";
import { SignInForm } from "@/features/auth";

export function LoginPage({ onSuccess }: { onSuccess: () => void }) {
  return (
    <OnboardingLayout>
      <h1 className="mb-8 text-3xl font-semibold tracking-tight">Sign in to FreeSync</h1>
      <SignInForm onSuccess={onSuccess} />
      <p className="mt-6 text-sm text-muted-foreground">
        Need an account? <Link to={ROUTES.signup} className="text-foreground underline">Sign up</Link>
      </p>
    </OnboardingLayout>
  );
}

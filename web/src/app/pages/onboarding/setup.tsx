import { ROUTES } from "@/utils/constants";
import { Link } from "react-router-dom";
import { OnboardingLayout } from "@/app/layouts/onboarding";
import { ConnectionForm } from "@/features/dashboard/components/connection";

export function StorageSetupPage() {
  return (
    <OnboardingLayout>
      <div className="mb-8">
        <h1 className="text-3xl font-semibold tracking-tight">
          Connect your first storage
        </h1>
        <p className="mt-2 text-sm leading-relaxed text-muted-foreground">
          Choose a provider and give the connection a name you’ll recognize in
          FreeSync.
        </p>
      </div>
      <ConnectionForm />
      <Link to={ROUTES.welcome} className="mt-6 inline-block text-sm underline underline-offset-4">Back to welcome</Link>
    </OnboardingLayout>
  );
}

import { ROUTES } from "@/utils/constants";
import { Link } from "react-router-dom";
import { OnboardingLayout } from "@/app/layouts/onboarding";
import { SharedWorkspacesPage } from "../dashboard/workspaces";

export function ServerPage() {
  return (
    <OnboardingLayout>
      <SharedWorkspacesPage onboarding />
      <Link to={ROUTES.welcome} className="mt-6 inline-block text-sm underline underline-offset-4">Back to welcome</Link>
    </OnboardingLayout>
  );
}

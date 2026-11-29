import type { ReactNode } from "react";
import { Navigate, Route, Routes } from "react-router-dom";
import { useManagedDrives } from "@/features/dashboard/hooks/drives";
import { Button } from "@/components/ui/button";
import { StatusMessage } from "@/components/ui/status";
import { OnboardingLayout } from "../layouts/onboarding";
import { LoginPage } from "../pages/onboarding/login";
import { AuthorizeMountPage } from "../pages/onboarding/authorize";
import { SignupPage } from "../pages/onboarding/signup";

export function ManagedDashboardRoutes({
  dashboard,
}: {
  dashboard: ReactNode;
}) {
  const { inventory, refresh } = useManagedDrives();
  if (inventory.state === "loading" || inventory.state === "error") {
    return (
      <OnboardingLayout>
        <StatusMessage
          loading={inventory.state === "loading"}
          error={inventory.state === "error"}
          title={
            inventory.state === "error"
              ? "Couldn’t check your FreeSync session"
              : "Checking your FreeSync session…"
          }
        />
        {inventory.state === "error" && (
          <Button className="mt-4" onClick={() => void refresh()}>
            Retry
          </Button>
        )}
      </OnboardingLayout>
    );
  }

  if (inventory.state === "signed-out") {
    return (
      <Routes>
        <Route
          path="/login"
          element={<LoginPage onSuccess={() => void refresh()} />}
        />
        <Route path="/authorize" element={<AuthorizeMountPage signedIn={false} onSignIn={() => void refresh()} />} />
        <Route path="/signup" element={<SignupPage />} />
        <Route path="*" element={<Navigate replace to="/login" />} />
      </Routes>
    );
  }

  return (
    <Routes>
      <Route path="/" element={dashboard} />
      <Route path="/authorize" element={<AuthorizeMountPage signedIn onSignIn={() => void refresh()} />} />
      <Route path="*" element={<Navigate replace to="/" />} />
    </Routes>
  );
}

import { ROUTES } from "@/utils/constants";
import { Layers3 } from "lucide-react";
import { Navigate, NavLink, Route, Routes } from "react-router-dom";
import { useManagedDrives } from "@/features/dashboard/hooks/drives";
import { Button } from "@/components/ui/button";
import { StatusMessage } from "@/components/ui/status";
import { DashboardLayout } from "../layouts/dashboard";
import { ManagedDrivesPage } from "../pages/dashboard/drives";
import { OnboardingLayout } from "../layouts/onboarding";
import { InvitePage } from "../pages/onboarding/invite";
import { LoginPage } from "../pages/onboarding/login";
import { AuthorizeMountPage } from "../pages/onboarding/authorize";
import { SignupPage } from "../pages/onboarding/signup";

export function ManagedDashboardRoutes() {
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
          path={ROUTES.login}
          element={<LoginPage onSuccess={() => void refresh()} />}
        />
        <Route
          path={ROUTES.authorize}
          element={
            <AuthorizeMountPage
              signedIn={false}
              onSignIn={() => void refresh()}
            />
          }
        />
        <Route path={`${ROUTES.invite}/:drive`} element={<InvitePage />} />
        <Route path={ROUTES.signup} element={<SignupPage />} />
        <Route path="*" element={<Navigate replace to={ROUTES.login} />} />
      </Routes>
    );
  }

  return (
    <Routes>
      <Route
        path="/"
        element={
          <DashboardLayout
            title="Shared drives"
            navigation={
              <NavLink to="/" end className="dashboard-link">
                <Layers3 aria-hidden="true" className="size-4 shrink-0" />
                Shared drives
              </NavLink>
            }
          >
            <ManagedDrivesPage />
          </DashboardLayout>
        }
      />
      <Route path={`${ROUTES.invite}/:drive`} element={<InvitePage />} />
      <Route
        path={ROUTES.authorize}
        element={
          <AuthorizeMountPage signedIn onSignIn={() => void refresh()} />
        }
      />
      <Route path="*" element={<Navigate replace to="/" />} />
    </Routes>
  );
}

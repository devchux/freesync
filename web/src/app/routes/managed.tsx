import { RefreshCw } from "lucide-react";
import { ROUTES } from "@/utils/constants";
import { Activity, FolderOpen, Layers3, LogOut, Settings, Trash2 } from "lucide-react";
import { Navigate, NavLink, Route, Routes, Outlet, useLocation } from "react-router-dom";
import { useManagedDrives } from "@/features/dashboard/hooks/drives";
import { Button } from "@/components/ui/button";
import { toast } from "@/components/ui/toast";
import { useSignOut } from "@/features/auth";
import { StatusMessage } from "@/components/ui/status";
import { DashboardLayout } from "../layouts/dashboard";
import { FilesPage } from "../pages/dashboard/files";
import { VersionHistorySettings } from "@/features/dashboard/components/version-history";
import { ManagedDrivesPage } from "../pages/dashboard/drives";
import { OnboardingLayout } from "../layouts/onboarding";
import { InvitePage } from "../pages/onboarding/invite";
import { LoginPage } from "../pages/onboarding/login";
import { AuthorizeMountPage } from "../pages/onboarding/authorize";
import { localDashboardURL } from "@/utils/urls";
import { SignupPage } from "../pages/onboarding/signup";

export function ManagedDashboardRoutes() {
  const { pathname } = useLocation();
  const { inventory, refresh, markSignedOut } = useManagedDrives();
  const { mutateAsync: signOut, isPending: signingOut } = useSignOut();

  async function handleSignOut() {
    try {
      await signOut();
      await markSignedOut();
      toast.add({ title: "Signed out" });
    } catch {
      toast.add({ title: "Couldn’t sign out", description: "Try again in a moment." });
    }
  }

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
            <RefreshCw aria-hidden="true" data-icon="inline-start" />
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

  const rows = inventory.state === "ready" ? inventory.rows : [];
  return (
    <Routes>
      <Route
        element={
          <DashboardLayout
            title={pathname === ROUTES.files ? "Files" : pathname === ROUTES.trash ? "Trash" : pathname === ROUTES.activity ? "Activity" : pathname === ROUTES.settings ? "Settings" : "Shared drives"}
            sidebarFooter={
              <Button
                variant="ghost"
                className="min-h-11 w-full justify-start"
                onClick={() => void handleSignOut()}
                disabled={signingOut}
              >
                <LogOut aria-hidden="true" data-icon="inline-start" />
                {signingOut ? "Signing out…" : "Sign out"}
              </Button>
            }
            navigation={
              <>
                <NavLink to="/" end className="dashboard-link">
                  <Layers3 aria-hidden="true" className="size-4 shrink-0" />
                  Shared drives
                </NavLink>
                <NavLink to={ROUTES.files} className="dashboard-link">
                  <FolderOpen aria-hidden="true" className="size-4 shrink-0" />
                  Files
                </NavLink>
                <NavLink to={ROUTES.trash} className="dashboard-link">
                  <Trash2 aria-hidden="true" className="size-4 shrink-0" />
                  Trash
                </NavLink>
                <NavLink to={ROUTES.activity} className="dashboard-link">
                  <Activity aria-hidden="true" className="size-4 shrink-0" />
                  Activity
                </NavLink>
                <NavLink to={ROUTES.settings} className="dashboard-link">
                  <Settings aria-hidden="true" className="size-4 shrink-0" />
                  Settings
                </NavLink>
              </>
            }
          >
            <Outlet />
          </DashboardLayout>
        }
      >
        <Route index element={<ManagedDrivesPage />} />
        <Route path={ROUTES.files} element={<FilesPage key="files"
          drives={rows.filter((drive) => !drive.pending).map((drive) => drive.name).sort()}
          writableDrives={rows.filter((drive) => !drive.pending && drive.access !== "Read only").map((drive) => drive.name)}
        />} />
        <Route path={ROUTES.trash} element={<FilesPage key="trash" trash
          drives={rows.filter((drive) => !drive.pending).map((drive) => drive.name).sort()}
          writableDrives={rows.filter((drive) => !drive.pending && drive.access !== "Read only").map((drive) => drive.name)}
        />} />
        <Route path={ROUTES.activity} element={
          <StatusMessage title="Mount activity on this computer">
            <a className="underline" href={localDashboardURL(ROUTES.activity).href}>Open local Activity</a>
          </StatusMessage>
        } />
        <Route path={ROUTES.settings} element={<VersionHistorySettings drives={rows.filter((drive) => drive.owner).map((drive) => drive.name)} />} />
      </Route>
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

import { NavLink, Outlet } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { HardDriveDownload, Server, ServerCog, Settings, Terminal } from "lucide-react";
import { StatusMessage } from "@/components/ui/status";
import {
  useDashboardMode,
  modes,
  type Mode,
} from "@/features/dashboard";
import { DirectDashboardRoutes } from "./routes/direct";
import { ManagedDashboardRoutes } from "./routes/managed";
import { ManagedDrivesPage } from "./pages/dashboard/drives";
import { DashboardLayout } from "./layouts/dashboard";
import { OnboardingLayout } from "./layouts/onboarding";

function DashboardNavigation({ mode }: { mode: Mode }) {
  const { icon: Icon } = modes[mode];
  if (mode === "direct") {
    return (
      <>
        <NavLink to="/connections" className="dashboard-link">
          <Icon aria-hidden="true" className="size-4 shrink-0" />
          Connections
        </NavLink>
        <NavLink to="/settings" className="dashboard-link">
          <Settings aria-hidden="true" className="size-4 shrink-0" />
          Settings
        </NavLink>
        <NavLink to="/server" className="dashboard-link">
          <Server aria-hidden="true" className="size-4 shrink-0" />
          Open a server
        </NavLink>
        <NavLink to="/host" className="dashboard-link">
          <ServerCog aria-hidden="true" className="size-4 shrink-0" />
          Host a server
        </NavLink>
        <NavLink to="/mount" className="dashboard-link">
          <HardDriveDownload aria-hidden="true" className="size-4 shrink-0" />
          Mount shared drive
        </NavLink>
      </>
    );
  }
  return (
    <>
      <a href="#inventory" className="dashboard-link">
        <Icon aria-hidden="true" className="size-4 shrink-0" />
        Drive overview
      </a>
      <a href="#setup" className="dashboard-link">
        <Terminal aria-hidden="true" className="size-4 shrink-0" />
        Mount setup
      </a>
    </>
  );
}

export function App() {
  const { data: mode, isError: failed, refetch } = useDashboardMode();

  if (!mode) {
    return (
      <OnboardingLayout>
        <StatusMessage
          title={failed ? "Couldn’t load the dashboard" : "Loading FreeSync…"}
          error={failed}
          loading={!failed}
        />
        {failed && (
          <Button className="mt-4" onClick={() => void refetch()}>
            Retry
          </Button>
        )}
      </OnboardingLayout>
    );
  }

  if (mode === "direct") {
    return (
      <DirectDashboardRoutes dashboard={
        <DashboardLayout title={modes.direct.title} navigation={<DashboardNavigation mode="direct" />}>
          <Outlet />
        </DashboardLayout>
      } />
    );
  }

  return (
    <ManagedDashboardRoutes dashboard={
      <DashboardLayout title={modes.managed.title} navigation={<DashboardNavigation mode="managed" />}>
        <ManagedDrivesPage />
      </DashboardLayout>
    } />
  );
}

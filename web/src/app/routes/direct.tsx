import {
  HardDrive,
  HardDriveDownload,
  Settings,
} from "lucide-react";
import {
  Link,
  Navigate,
  NavLink,
  Outlet,
  Route,
  Routes,
  matchPath,
  useLocation,
  useSearchParams,
} from "react-router-dom";
import { DashboardLayout } from "@/app/layouts/dashboard";
import { OnboardingLayout } from "@/app/layouts/onboarding";
import { Button, buttonVariants } from "@/components/ui/button";
import { StatusMessage } from "@/components/ui/status";
import { useDirectConnections } from "@/features/dashboard/hooks/storage";
import { StorageConnectionsPage } from "../pages/dashboard/connections";
import { StorageSettingsPage } from "../pages/dashboard/settings";
import { StorageSetupPage } from "../pages/onboarding/setup";
import { WelcomePage } from "../pages/onboarding/welcome";
import { HostPage } from "../pages/dashboard/host";
import { SharedMountPage } from "../pages/dashboard/mount";
import { ServerPage } from "../pages/onboarding/server";

export function DirectDashboardRoutes() {
  const connections = useDirectConnections();
  const [params] = useSearchParams();
  const { pathname } = useLocation();

  if (!connections.data) {
    return (
      <OnboardingLayout>
        <StatusMessage
          loading={connections.isPending}
          error={connections.isError}
          title={
            connections.isError
              ? "Couldn’t load storage connections"
              : "Loading storage connections…"
          }
        />
        {connections.isError && (
          <Button className="mt-4" onClick={() => void connections.refetch()}>
            Retry
          </Button>
        )}
      </OnboardingLayout>
    );
  }

  const hasConnections = connections.data.length > 0;
  const landing = hasConnections ? "/connections" : "/welcome";
  const pages = [
    {
      path: "/connections",
      label: "Connections",
      title: "Storage connections",
      icon: HardDrive,
      element: hasConnections ? (
        <StorageConnectionsPage connections={connections.data} />
      ) : (
        <section className="space-y-4">
          <header className="dashboard-heading">
            <h1>Storage connections</h1>
          </header>
          <StatusMessage title="No storage connections">
            Connect a bucket or other storage provider to browse or mount your
            files.
          </StatusMessage>
          <Link to="/setup" className={buttonVariants()}>
            Connect storage
          </Link>
        </section>
      ),
    },
    {
      path: "/mount",
      label: "Mount shared drive",
      title: "Mount a shared drive",
      icon: HardDriveDownload,
      element: <SharedMountPage />,
    },
    {
      path: "/settings",
      label: "Settings",
      title: "Storage settings",
      icon: Settings,
      element: <StorageSettingsPage connections={connections.data} />,
    },
  ];
  const title = matchPath("/settings/sharing", pathname) ? "Sharing" : pages.find(({ path }) => matchPath(path, pathname))?.title;
  const navigation = pages.map(({ path, label, icon: Icon }) => (
    <NavLink key={path} to={path} end={path !== "/settings"} className="dashboard-link">
      <Icon aria-hidden="true" className="size-4 shrink-0" />
      {label}
    </NavLink>
  ));

  return (
    <Routes>
      <Route
        path="/welcome"
        element={<WelcomePage hasConnections={hasConnections} />}
      />
      <Route path="/server" element={<ServerPage />} />
      <Route
        path="/setup"
        element={
          hasConnections ? (
            <Navigate
              replace
              to={params.get("next") === "sharing" || params.get("next") === "host" ? "/settings/sharing" : landing}
            />
          ) : (
            <StorageSetupPage />
          )
        }
      />
      <Route
        element={
          <DashboardLayout title={title} navigation={navigation}>
            <Outlet />
          </DashboardLayout>
        }
      >
        {pages.map(({ path, element }) => (
          <Route key={path} path={path} element={element} />
        ))}
        <Route path="/settings/sharing" element={<HostPage connections={connections.data} />} />
        <Route path="/host" element={<Navigate replace to="/settings/sharing" />} />
      </Route>
      <Route path="*" element={<Navigate replace to={landing} />} />
    </Routes>
  );
}

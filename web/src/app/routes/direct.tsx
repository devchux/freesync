import { HardDrive, Layers3, Settings } from "lucide-react";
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
import { Button } from "@/components/ui/button";
import { StatusMessage } from "@/components/ui/status";
import { useDirectConnections } from "@/features/dashboard/hooks/storage";
import { StorageConnectionsPage } from "../pages/dashboard/connections";
import { SettingsPage } from "../pages/dashboard/settings";
import { StorageSetupPage } from "../pages/onboarding/setup";
import { WelcomePage } from "../pages/onboarding/welcome";
import { HostPage } from "../pages/dashboard/host";
import { SharedMountPage } from "../pages/dashboard/mount";
import { SharedWorkspacesPage } from "../pages/dashboard/workspaces";
import { ServerPage } from "../pages/onboarding/server";

export function DirectDashboardRoutes() {
  const connections = useDirectConnections();
  const [params] = useSearchParams();
  const { pathname } = useLocation();

  const independent = ["/shared", "/server", "/mount", "/settings"].some((path) => matchPath(path, pathname));
  if (!connections.data && !independent) {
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

  const savedConnections = connections.data ?? [];
  const hasConnections = savedConnections.length > 0;
  const landing = hasConnections ? "/connections" : "/welcome";
  const pages = [
    {
      path: "/connections",
      label: "Storage",
      title: "Storage",
      icon: HardDrive,
      element: <StorageConnectionsPage connections={savedConnections} />,
    },
    {
      path: "/shared",
      label: "Shared drives",
      title: "Shared drives",
      icon: Layers3,
      element: <SharedWorkspacesPage />,
    },
    {
      path: "/settings",
      label: "Settings",
      title: "Settings",
      icon: Settings,
      element: <SettingsPage />,
    },
  ];
  const mounting = Boolean(matchPath("/mount", pathname));
  const title = mounting
    ? "Mount a shared drive"
    : matchPath("/settings/sharing", pathname)
      ? "Sharing"
      : pages.find(({ path }) => matchPath(path, pathname))?.title;
  const navigation = pages.map(({ path, label, icon: Icon }) => {
    const content = <><Icon aria-hidden="true" className="size-4 shrink-0" />{label}</>;
    return mounting && path === "/shared" ? (
      <Link key={path} to={path} aria-current="location" className="dashboard-link">{content}</Link>
    ) : (
      <NavLink key={path} to={path} end={path !== "/settings"} className="dashboard-link">{content}</NavLink>
    );
  });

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
        <Route path="/mount" element={<SharedMountPage />} />
        <Route path="/settings/sharing" element={<HostPage connections={savedConnections} />} />
        <Route path="/host" element={<Navigate replace to="/settings/sharing" />} />
      </Route>
      <Route path="*" element={<Navigate replace to={landing} />} />
    </Routes>
  );
}

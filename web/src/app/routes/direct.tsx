import { RefreshCw } from "lucide-react";
import { ROUTES, SETTINGS_LINKS } from "@/utils/constants";
import { useState } from "react";
import { Activity, ArrowLeft, ChevronDown, FolderOpen, HardDrive, Settings, Trash2 } from "lucide-react";
import {
  Navigate,
  Link,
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
import {
  AddStorageConnectionPage,
  StorageConnectionsPage,
  StorageFilesPage,
} from "../pages/dashboard/connections";
import { ActivityPage } from "../pages/dashboard/activity";
import { FilesPage } from "../pages/dashboard/files";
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

  const currentSetting = SETTINGS_LINKS.find(({ path }) =>
    matchPath(path, pathname),
  );
  const onSettings = Boolean(
    currentSetting || matchPath(ROUTES.settings, pathname),
  );
  const [disclosure, setDisclosure] = useState<{
    pathname: string;
    open: boolean;
  }>();
  const settingsOpen =
    disclosure?.pathname === pathname ? disclosure.open : onSettings;
  const independent =
    currentSetting ||
    [ROUTES.server, ROUTES.settings, ROUTES.addStorage, ROUTES.activity].some((path) =>
      matchPath(path, pathname),
    );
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
            <RefreshCw aria-hidden="true" data-icon="inline-start" />
            Retry
          </Button>
        )}
      </OnboardingLayout>
    );
  }

  const savedConnections = connections.data ?? [];
  const hasConnections = savedConnections.length > 0;
  const landing = hasConnections ? ROUTES.storage : ROUTES.welcome;
  const title =
    currentSetting?.label ??
    (onSettings
      ? "Settings"
      : (matchPath(ROUTES.storageFiles, pathname) || matchPath(ROUTES.files, pathname))
        ? "Files"
        : matchPath(ROUTES.addStorage, pathname)
          ? "Add a storage connection"
          : matchPath(ROUTES.trash, pathname) ? "Trash" : matchPath(ROUTES.activity, pathname) ? "Activity" : "Storage");
  const navigation = (
    <>
      <NavLink to={ROUTES.storage} className="dashboard-link">
        <HardDrive aria-hidden="true" className="size-4 shrink-0" />
        Storage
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
      <div className="grid gap-1 max-md:basis-full">
        <div className="flex rounded-lg">
          <NavLink
            to={ROUTES.settings}
            end
            className="dashboard-link min-w-0 flex-1"
          >
            <Settings aria-hidden="true" className="size-4 shrink-0" />
            Settings
          </NavLink>
          <button
            type="button"
            aria-label={
              settingsOpen ? "Collapse Settings links" : "Expand Settings links"
            }
            aria-expanded={settingsOpen}
            aria-controls="dashboard-settings-links"
            className="grid min-w-11 place-items-center rounded-lg focus-visible:outline-2 focus-visible:outline-offset-2"
            onClick={() => setDisclosure({ pathname, open: !settingsOpen })}
          >
            <ChevronDown
              aria-hidden="true"
              className={settingsOpen ? "size-4" : "size-4 -rotate-90"}
            />
          </button>
        </div>
        <ul
          id="dashboard-settings-links"
          hidden={!settingsOpen}
          className="ms-5 border-s ps-2"
        >
          {SETTINGS_LINKS.map(({ path, label }) => (
            <li key={path}>
              <NavLink
                to={path}
                end
                className="dashboard-link dashboard-settings-sublink"
              >
                <span
                  aria-hidden="true"
                  className="size-1 shrink-0 rounded-full border border-current"
                />
                {label}
              </NavLink>
            </li>
          ))}
        </ul>
      </div>
    </>
  );

  return (
    <Routes>
      <Route
        path={ROUTES.welcome}
        element={<WelcomePage hasConnections={hasConnections} />}
      />
      <Route path={ROUTES.server} element={<ServerPage />} />
      <Route
        path={ROUTES.setup}
        element={
          hasConnections ? (
            <Navigate
              replace
              to={
                params.get("next") === "restore"
                  ? ROUTES.restoreBackup
                  : params.get("next") === "sharing" ||
                      params.get("next") === "host"
                    ? ROUTES.sharing
                    : landing
              }
            />
          ) : (
            <StorageSetupPage />
          )
        }
      />
      <Route
        element={
          <DashboardLayout
            title={title}
            navigation={navigation}
            sidebarFooter={
              <Link to={ROUTES.welcome} className="dashboard-link">
                <ArrowLeft aria-hidden="true" className="size-4 shrink-0" />
                Back to welcome
              </Link>
            }
          >
            <Outlet />
          </DashboardLayout>
        }
      >
        <Route
          path={ROUTES.storage}
          element={<StorageConnectionsPage connections={savedConnections} />}
        />
        <Route path={ROUTES.activity} element={<ActivityPage />} />
        <Route path={ROUTES.files} element={<FilesPage key="files" connections={savedConnections} />} />
        <Route path={ROUTES.trash} element={<FilesPage key="trash" trash connections={savedConnections} />} />
        <Route path={ROUTES.settings} element={<SettingsPage />} />
        <Route
          path={ROUTES.storageFiles}
          element={<StorageFilesPage connections={savedConnections} />}
        />
        <Route
          path={ROUTES.addStorage}
          element={<AddStorageConnectionPage />}
        />
        <Route
          path={ROUTES.sharing}
          element={<HostPage key="sharing" connections={savedConnections} />}
        />
        <Route
          path={ROUTES.restoreBackup}
          element={
            <HostPage key="restore" connections={savedConnections} restoring />
          }
        />
        <Route
          path={ROUTES.openServer}
          element={<SharedWorkspacesPage openServerPage />}
        />
        <Route path={ROUTES.mountDrive} element={<SharedMountPage />} />
        <Route
          path="/host"
          element={<Navigate replace to={ROUTES.sharing} />}
        />
      </Route>
      <Route path="*" element={<Navigate replace to={landing} />} />
    </Routes>
  );
}

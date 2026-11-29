import type { ReactNode } from "react";
import { Navigate, Route, Routes, useSearchParams } from "react-router-dom";
import { OnboardingLayout } from "@/app/layouts/onboarding";
import { Button } from "@/components/ui/button";
import { StatusMessage } from "@/components/ui/status";
import { useDirectConnections } from "@/features/dashboard/hooks/storage";
import { StorageConnectionsPage } from "../pages/dashboard/connections";
import { StorageSettingsPage } from "../pages/dashboard/settings";
import { StorageSetupPage } from "../pages/onboarding/setup";
import { WelcomePage } from "../pages/onboarding/welcome";
import { HostPage } from "../pages/dashboard/host";
import { SharedMountPage } from "../pages/dashboard/mount";
import { ServerPage } from "../pages/onboarding/server";

export function DirectDashboardRoutes({ dashboard }: { dashboard: ReactNode }) {
  const connections = useDirectConnections();
  const [params] = useSearchParams();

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

  return (
    <Routes>
      <Route path="/welcome" element={<WelcomePage hasConnections={hasConnections} />} />
      <Route path="/server" element={<ServerPage />} />
      <Route path="/host" element={<HostPage connections={connections.data} />} />
      <Route path="/setup" element={hasConnections ? <Navigate replace to={params.get("next") === "host" ? "/host" : landing} /> : <StorageSetupPage />} />
      <Route element={dashboard}>
        <Route path="/mount" element={<SharedMountPage />} />
        <Route
          path="/connections"
          element={hasConnections ? <StorageConnectionsPage connections={connections.data} /> : <Navigate replace to={landing} />}
        />
        <Route
          path="/settings"
          element={<StorageSettingsPage connections={connections.data} />}
        />
      </Route>
      <Route path="*" element={<Navigate replace to={landing} />} />
    </Routes>
  );
}

import type { ReactNode } from "react";
import { Navigate, Route, Routes } from "react-router-dom";
import { OnboardingLayout } from "@/app/layouts/onboarding";
import { Button } from "@/components/ui/button";
import { StatusMessage } from "@/components/ui/status";
import { useDirectConnections } from "@/features/dashboard/hooks/storage";
import { StorageConnectionsPage } from "../pages/dashboard/connections";
import { StorageSettingsPage } from "../pages/dashboard/settings";
import { StorageSetupPage } from "../pages/onboarding/setup";

export function DirectDashboardRoutes({ dashboard }: { dashboard: ReactNode }) {
  const connections = useDirectConnections();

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

  if (connections.data.length === 0) {
    return (
      <Routes>
        <Route path="/setup" element={<StorageSetupPage />} />
        <Route path="*" element={<Navigate replace to="/setup" />} />
      </Routes>
    );
  }

  return (
    <Routes>
      <Route element={dashboard}>
        <Route
          path="/connections"
          element={<StorageConnectionsPage connections={connections.data} />}
        />
        <Route
          path="/settings"
          element={<StorageSettingsPage connections={connections.data} />}
        />
      </Route>
      <Route path="*" element={<Navigate replace to="/connections" />} />
    </Routes>
  );
}

import { Button } from "@/components/ui/button";
import { StatusMessage } from "@/components/ui/status";
import { useDashboardMode } from "@/features/dashboard";
import { DirectDashboardRoutes } from "./routes/direct";
import { ManagedDashboardRoutes } from "./routes/managed";
import { OnboardingLayout } from "./layouts/onboarding";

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

  return mode === "direct" ? (
    <DirectDashboardRoutes />
  ) : (
    <ManagedDashboardRoutes />
  );
}

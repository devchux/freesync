import { RefreshCw } from "lucide-react";
import { lazy, Suspense } from "react";
import { Button } from "@/components/ui/button";
import { StatusMessage } from "@/components/ui/status";
import { useDashboardMode } from "@/features/dashboard";
import { OnboardingLayout } from "./layouts/onboarding";

const DirectDashboardRoutes = lazy(() =>
  import("./routes/direct").then(({ DirectDashboardRoutes }) => ({
    default: DirectDashboardRoutes,
  })),
);
const ManagedDashboardRoutes = lazy(() =>
  import("./routes/managed").then(({ ManagedDashboardRoutes }) => ({
    default: ManagedDashboardRoutes,
  })),
);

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
            <RefreshCw aria-hidden="true" data-icon="inline-start" />
            Retry
          </Button>
        )}
      </OnboardingLayout>
    );
  }

  return (
    <Suspense
      fallback={
        <OnboardingLayout>
          <StatusMessage title="Loading FreeSync…" loading />
        </OnboardingLayout>
      }
    >
      {mode === "direct" ? <DirectDashboardRoutes /> : <ManagedDashboardRoutes />}
    </Suspense>
  );
}

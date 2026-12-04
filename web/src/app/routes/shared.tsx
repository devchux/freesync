import { Activity, FolderOpen, RefreshCw, Trash2 } from "lucide-react";
import { NavLink } from "react-router-dom";
import { OnboardingLayout } from "@/app/layouts/onboarding";
import { Button } from "@/components/ui/button";
import { StatusMessage } from "@/components/ui/status";
import { ROUTES } from "@/utils/constants";

const fileLinks = [
  { path: ROUTES.files, label: "Files", Icon: FolderOpen },
  { path: ROUTES.trash, label: "Trash", Icon: Trash2 },
  { path: ROUTES.activity, label: "Activity", Icon: Activity },
];

export function DashboardFileLinks() {
  return fileLinks.map(({ path, label, Icon }) => (
    <NavLink key={path} to={path} className="dashboard-link">
      <Icon aria-hidden="true" className="size-4 shrink-0" />
      {label}
    </NavLink>
  ));
}

type RouteLoadStatusProps = {
  loading: boolean;
  error: boolean;
  loadingTitle: string;
  errorTitle: string;
  retry: () => void;
};

export function RouteLoadStatus({
  loading,
  error,
  loadingTitle,
  errorTitle,
  retry,
}: RouteLoadStatusProps) {
  return (
    <OnboardingLayout>
      <StatusMessage
        loading={loading}
        error={error}
        title={error ? errorTitle : loadingTitle}
      />
      {error && (
        <Button className="mt-4" onClick={retry}>
          <RefreshCw aria-hidden="true" data-icon="inline-start" />
          Retry
        </Button>
      )}
    </OnboardingLayout>
  );
}

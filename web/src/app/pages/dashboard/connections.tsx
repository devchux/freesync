import type { SavedConnection } from "@/features/dashboard/api/storage";
import { ConnectionMounts } from "@/features/dashboard/components/mounts";

export function StorageConnectionsPage({ connections }: { connections: SavedConnection[] }) {
  return (
    <section className="flex flex-col gap-4">
      <header className="dashboard-heading">
        <h1>Storage connections</h1>
      </header>
      <ConnectionMounts connections={connections} />
    </section>
  );
}

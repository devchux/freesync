import type { SavedConnection } from "@/features/dashboard/api/storage";
import { ConnectionMounts } from "@/features/dashboard/components/mounts";

export function StorageConnectionsPage({ connections }: { connections: SavedConnection[] }) {
  return (
    <section className="flex flex-col gap-4">
      <h1 className="text-3xl font-semibold tracking-tight">
        Storage connections
      </h1>
      <ConnectionMounts connections={connections} />
    </section>
  );
}

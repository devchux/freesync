import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { StatusMessage } from "@/components/ui/status";
import type { SavedConnection } from "@/features/dashboard/api/storage";
import { ConnectionForm } from "@/features/dashboard/components/connection";
import { ConnectionMounts } from "@/features/dashboard/components/mounts";

export function StorageConnectionsPage({ connections }: { connections: SavedConnection[] }) {
  const [adding, setAdding] = useState(false);
  return (
    <section className="grid gap-5">
      <header className="dashboard-heading">
        <div>
          <h1>Storage</h1>
          <p>Browse or mount your connected buckets and other storage.</p>
        </div>
        {!adding && <Button onClick={() => setAdding(true)}>Add storage</Button>}
      </header>
      {adding && (
        <Card className="w-full max-w-2xl">
          <CardHeader><CardTitle>Add a storage connection</CardTitle></CardHeader>
          <CardContent>
            <ConnectionForm hasCancel onCancel={() => setAdding(false)} onSaved={() => setAdding(false)} />
          </CardContent>
        </Card>
      )}
      {connections.length > 0 ? <ConnectionMounts connections={connections} /> : !adding && (
        <StatusMessage title="No storage connections">Add storage to browse or mount your files.</StatusMessage>
      )}
    </section>
  );
}

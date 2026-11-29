import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import type { SavedConnection } from "@/features/dashboard/api/storage";
import { ConnectionForm } from "@/features/dashboard/components/connection";
import { providers } from "@/features/dashboard/components/setup";

export function StorageSettingsPage({
  connections,
}: {
  connections: SavedConnection[];
}) {
  const [adding, setAdding] = useState(false);
  return (
    <section className="flex flex-col gap-4">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-3xl font-semibold tracking-tight">
          Storage settings
        </h1>
        {!adding && (
          <Button onClick={() => setAdding(true)}>Add storage</Button>
        )}
      </header>
      {adding && (
        <Card>
          <CardHeader>
            <CardTitle>Add a connection</CardTitle>
          </CardHeader>
          <CardContent>
            <ConnectionForm onSaved={() => setAdding(false)} />
            <Button
              className="mt-3"
              variant="ghost"
              onClick={() => setAdding(false)}
            >
              Cancel
            </Button>
          </CardContent>
        </Card>
      )}
      <Card>
        <CardContent>
          <ul className="divide-y">
            {connections.map((connection) => (
              <li
                key={connection.id}
                className="flex flex-wrap items-baseline justify-between gap-x-4 py-3"
              >
                <span className="font-medium break-all">{connection.name}</span>
                <span className="text-sm text-muted-foreground">
                  {providers[connection.provider]?.label ?? connection.provider}
                </span>
              </li>
            ))}
          </ul>
        </CardContent>
      </Card>
    </section>
  );
}

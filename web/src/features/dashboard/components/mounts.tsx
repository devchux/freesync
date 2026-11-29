import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { StatusMessage } from "@/components/ui/status";
import type { SavedConnection } from "../api/storage";
import { useMountStatus } from "../hooks/storage";
import { providers } from "./setup";
import { BrowseConnection } from "./browse";
import { MountConnection } from "./mount";

export function ConnectionMounts({ connections }: { connections: SavedConnection[] }) {
  const [selected, setSelected] = useState<string>();
  const [browsing, setBrowsing] = useState<string>();
  const status = useMountStatus();
  const busy =
    status.data?.state === "starting" || status.data?.state === "mounted";

  return (
    <>
      {status.isError && (
        <StatusMessage error title="Couldn’t check mount status">
          FreeSync will retry automatically.
        </StatusMessage>
      )}
      {status.data?.supported === false && (
        <StatusMessage title="Mounting requires a mount-enabled build">
          Build FreeSync with macFUSE, FUSE 3, or WinFsp to mount on this
          computer.
        </StatusMessage>
      )}
      {status.data?.state === "error" && (
        <StatusMessage error title="Couldn’t mount the drive">
          Check the FreeSync terminal for details, then try again.
        </StatusMessage>
      )}
      {status.data?.state === "mounted" && (
        <StatusMessage title="Drive mounted">
          Open <code className="break-all">{status.data.location}</code> in your
          file manager.{" "}
          {status.data.writable ? "Read and write." : "Read only."}
        </StatusMessage>
      )}
      <ul className="grid gap-3 sm:grid-cols-2">
        {connections.map((connection) => (
          <li key={connection.id} className="min-w-0">
            <Card>
              <CardHeader>
                <CardTitle className="break-all">{connection.name}</CardTitle>
                <CardDescription>
                  {providers[connection.provider]?.label ?? connection.provider}
                </CardDescription>
              </CardHeader>
              <CardContent>
                {selected === connection.id ? (
                  <MountConnection
                    connection={connection}
                    status={status.data}
                    disabled={Boolean(busy) || status.isError}
                    onClose={() => setSelected(undefined)}
                  />
                ) : (
                  <Button
                    variant="outline"
                    disabled={!status.data?.supported || busy || status.isError}
                    onClick={() => setSelected(connection.id)}
                  >
                    {status.data?.connectionId === connection.id && busy
                      ? status.data.state === "mounted"
                        ? "Mounted"
                        : "Mounting…"
                      : "Mount on this computer"}
                  </Button>
                )}
                <Button variant="outline" className="ms-2" aria-expanded={browsing === connection.id}
                  onClick={() => setBrowsing(browsing === connection.id ? undefined : connection.id)}>
                  {browsing === connection.id ? "Close file browser" : "Browse files"}
                </Button>
                {browsing === connection.id && <BrowseConnection connection={connection} />}
              </CardContent>
            </Card>
          </li>
        ))}
      </ul>
    </>
  );
}

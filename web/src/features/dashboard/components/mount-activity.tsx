import { Unplug } from "lucide-react";
import { Button } from "@/components/ui/button";
import { StatusMessage } from "@/components/ui/status";
import { useStopMount } from "../hooks/mount";
import type { MountStatus } from "../types";

export function MountActivity({ status }: { status?: MountStatus }) {
  const stop = useStopMount();
  const state = status?.state;
  const syncLabel = {
    pending: "Cloud sync pending",
    uploading: "Uploading changes",
    synced: "Cloud sync complete",
    "needs attention": "Cloud sync needs attention",
  };

  if (state === "error") {
    return (
      <StatusMessage error title="Couldn’t mount the drive">
        Check the FreeSync terminal for details, then try again.
      </StatusMessage>
    );
  }
  if (state === "stopping") {
    return (
      <StatusMessage loading title="Unmounting…">
        Close any files open on the drive if unmounting takes longer than
        expected.
      </StatusMessage>
    );
  }
  if (state !== "starting" && state !== "mounted") return null;

  return (
    <div className="grid gap-2">
      {state === "starting" ? (
        <StatusMessage loading title="Mounting…" />
      ) : (
        <StatusMessage title="Drive mounted">
          Open <code className="break-all">{status?.location}</code> in your
          file manager. {status?.writable ? "Read and write." : "Read only."}
          {status?.sync && <span className="block">{syncLabel[status.sync]}</span>}
        </StatusMessage>
      )}
      <Button
        type="button"
        variant="outline"
        className="justify-self-start"
        disabled={stop.isPending}
        onClick={() => stop.mutate()}
      >
        <Unplug aria-hidden="true" data-icon="inline-start" />
        {state === "starting" ? "Cancel mount" : "Unmount"}
      </Button>
      {stop.isError && (
        <StatusMessage error title="Couldn’t unmount the drive">
          Try again.
        </StatusMessage>
      )}
    </div>
  );
}

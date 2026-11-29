import { useState } from "react";
import { Button } from "@/components/ui/button";
import { toast } from "@/components/ui/toast";
import { driveURL, localMountURL } from "@/utils/urls";
import { updateDrive } from "../api/drives";
import type { Row } from "../types";
import { DriveAccess } from "./access";

export function DriveActions({ drive, onChanged }: { drive: Row; onChanged: () => void }) {
  const [pending, setPending] = useState(false);

  async function accept() {
    setPending(true);
    try {
      await updateDrive(drive.name, "accept");
      onChanged();
      toast.add({ title: "Invitation accepted" });
    } catch {
      toast.add({ title: "Couldn’t accept the invitation", description: "Refresh the drive list and try again." });
    } finally {
      setPending(false);
    }
  }

  if (drive.pending) {
    return <Button variant="outline" disabled={pending} onClick={() => void accept()}>
      {pending ? "Accepting…" : "Accept invitation"}
    </Button>;
  }

  return (
    <div className="grid gap-2">
      <a href={localMountURL(window.location.origin, drive.name)} className="underline underline-offset-4">Mount on this computer</a>
      <a href={driveURL(drive.name, "export")} download={`${drive.name}.tar`} className="underline underline-offset-4">Export files</a>
      {drive.owner && <DriveAccess drive={drive.name} />}
    </div>
  );
}

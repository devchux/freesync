import { useState } from "react";
import { Button } from "@/components/ui/button";
import { toast } from "@/components/ui/toast";
import { driveURL, updateDrive } from "../api/drives";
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

  const localMount = new URL("http://127.0.0.1:8385/mount");
  localMount.search = new URLSearchParams({ server: window.location.origin, drive: drive.name }).toString();
  return (
    <div className="grid gap-2">
      <a href={localMount.href} className="underline underline-offset-4">Mount on this computer</a>
      <a href={driveURL(drive.name, "export")} download={`${drive.name}.tar`} className="underline underline-offset-4">Export files</a>
      {drive.owner && <DriveAccess drive={drive.name} />}
    </div>
  );
}

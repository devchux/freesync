import { Check, Folder, FolderOpen } from "lucide-react";
import { useState } from "react";
import { Button } from "@/components/ui/button";
import { toast } from "@/components/ui/toast";
import { driveURL, localMountURL } from "@/utils/urls";
import { updateDrive } from "../api/drives";
import type { Row } from "../types";
import { DriveAccess } from "./access";
import { ManagedFiles } from "./managed-files";

export function DriveActions({ drive, onChanged }: { drive: Row; onChanged: () => void }) {
  const [pending, setPending] = useState(false);
  const [browsing, setBrowsing] = useState(false);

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
      <Check aria-hidden="true" data-icon="inline-start" />
      {pending ? "Accepting…" : "Accept invitation"}
    </Button>;
  }

  return (
    <div className="grid gap-2">
      <Button variant="outline" className="justify-self-start" aria-expanded={browsing} onClick={() => setBrowsing(!browsing)}>
        {browsing ? <Folder aria-hidden="true" data-icon="inline-start" /> : <FolderOpen aria-hidden="true" data-icon="inline-start" />}
        {browsing ? "Hide files" : "Browse files"}
      </Button>
      {browsing && <ManagedFiles drive={drive.name} writable={drive.access !== "Read only"} />}
      <a href={localMountURL(window.location.origin, drive.name, drive.access !== "Read only")} className="underline underline-offset-4">Mount on this computer</a>
      <a href={driveURL(drive.name, "export")} download={`${drive.name}.tar`} className="underline underline-offset-4">Export files</a>
      {drive.owner && <DriveAccess drive={drive.name} />}
    </div>
  );
}

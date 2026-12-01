import { HardDrive, X } from "lucide-react";
import { useId, type FormEvent } from "react";
import { Button } from "@/components/ui/button";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { toast } from "@/components/ui/toast";
import type { MountStatus, SavedConnection } from "../types";
import { useMountStorage } from "../hooks/storage";

export function MountConnection({
  connection,
  status,
  disabled,
  onClose,
}: {
  connection: SavedConnection;
  status?: MountStatus;
  disabled: boolean;
  onClose: () => void;
}) {
  const id = useId();
  const mount = useMountStorage();

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const values = new FormData(event.currentTarget);
    try {
      await mount.mutateAsync({
        connectionId: connection.id,
        passphrase: String(values.get("passphrase") ?? ""),
        writable: values.has("writable"),
      });
      onClose();
    } catch (cause) {
      toast.add({
        type: "error",
        title: "Couldn’t mount the connection",
        description: cause instanceof Error ? cause.message : "Try again.",
        priority: "high",
      });
    } finally {
      mount.reset();
    }
  }

  return (
    <form onSubmit={submit} className="flex flex-col gap-3">
      <fieldset
        disabled={disabled || mount.isPending || !status?.supported}
        className="flex min-w-0 flex-col gap-3"
      >
        {connection.provider === "sftp" && (
          <Field>
            <FieldLabel htmlFor={id}>
              SSH key passphrase (if required)
            </FieldLabel>
            <Input id={id} type="password" name="passphrase" />
          </Field>
        )}
        {(connection.provider === "s3" ||
          connection.provider === "azure-blob") && (
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" name="writable" /> Enable write access
          </label>
        )}
        <div className="flex flex-wrap gap-2">
          <Button type="submit">
            <HardDrive aria-hidden="true" data-icon="inline-start" />
            {mount.isPending ? "Mounting…" : "Mount drive"}
          </Button>
          <Button type="button" variant="ghost" onClick={onClose}>
            <X aria-hidden="true" data-icon="inline-start" />
            Cancel
          </Button>
        </div>
      </fieldset>
    </form>
  );
}

import { useId, useState, type FormEvent } from "react";
import { Button } from "@/components/ui/button";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import type { MountStatus, SavedConnection } from "../api/storage";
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
  const [error, setError] = useState("");

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const values = new FormData(event.currentTarget);
    setError("");
    try {
      await mount.mutateAsync({
        connectionId: connection.id,
        passphrase: String(values.get("passphrase") ?? ""),
        writable: values.has("writable"),
      });
      onClose();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Try again.");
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
        {error && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <div className="flex flex-wrap gap-2">
          <Button type="submit">
            {mount.isPending ? "Mounting…" : "Mount drive"}
          </Button>
          <Button type="button" variant="ghost" onClick={onClose}>
            Cancel
          </Button>
        </div>
      </fieldset>
    </form>
  );
}

import { FolderPlus } from "lucide-react";
import { useState, type FormEvent } from "react";
import { isAxiosError } from "axios";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { updateDrive } from "../api/drives";

export function CreateDrive({ onCreated }: { onCreated: () => void }) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");

  async function create(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const name = String(new FormData(form).get("name") ?? "").trim();
    if (!name || [".", ".."].includes(name) || /[/\\]/.test(name)) {
      setError("Enter a drive name without slashes.");
      return;
    }
    setPending(true);
    setError("");
    try {
      await updateDrive(name, "create");
      form.reset();
      onCreated();
    } catch (cause) {
      setError(isAxiosError(cause) && cause.response?.status === 409
        ? "That drive name is already in use."
        : "Couldn’t create the drive. Check the name and try again.");
    } finally {
      setPending(false);
    }
  }

  return (
    <form onSubmit={create} className="flex flex-wrap items-end gap-3">
      <Field className="w-full max-w-xs" data-invalid={Boolean(error)}>
        <FieldLabel htmlFor="drive-name">Drive name</FieldLabel>
        <Input id="drive-name" name="name" required maxLength={255} disabled={pending}
          aria-invalid={Boolean(error)} aria-describedby={error ? "drive-name-error" : undefined} />
        {error && <FieldError id="drive-name-error">{error}</FieldError>}
      </Field>
      <Button type="submit" disabled={pending}><FolderPlus aria-hidden="true" data-icon="inline-start" /> {pending ? "Creating…" : "Create shared drive"}</Button>
    </form>
  );
}

import { useId, useState, type FormEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { loadMembers, updateDrive } from "../api/drives";

export function DriveAccess({ drive }: { drive: string }) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const members = useQuery({
    queryKey: ["dashboard", "managed", "members", drive],
    queryFn: ({ signal }) => loadMembers(drive, signal),
    enabled: open,
    gcTime: 0,
  });

  async function change(action: "invite" | "revoke", email: string, write?: boolean) {
    setPending(true);
    setError("");
    try {
      await updateDrive(drive, action, { email, write });
      await members.refetch();
      return true;
    } catch {
      setError(action === "invite"
        ? "Couldn’t invite this person. Check that they have an account on this server."
        : "Couldn’t revoke access. Try again.");
      return false;
    } finally {
      setPending(false);
    }
  }

  async function invite(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const values = new FormData(form);
    if (await change("invite", String(values.get("email") ?? "").trim(), values.has("write"))) {
      form.reset();
    }
  }

  return (
    <details className="mt-2" open={open} onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary className="cursor-pointer underline underline-offset-4">Manage access</summary>
      {open && (
        <div className="mt-3 grid gap-3">
          <form onSubmit={invite}>
            <fieldset disabled={pending} className="grid min-w-0 gap-2">
              <Field>
                <FieldLabel htmlFor={id}>Account email</FieldLabel>
                <Input id={id} name="email" type="email" required />
              </Field>
              <label className="flex gap-2"><input type="checkbox" name="write" /> Allow editing</label>
              <Button type="submit" variant="outline" className="justify-self-start">Send invitation</Button>
            </fieldset>
          </form>
          {error && <FieldError>{error}</FieldError>}
          {members.isPending && <p role="status">Loading members…</p>}
          {members.isError && <Button variant="outline" onClick={() => void members.refetch()}>Retry loading members</Button>}
          {members.data?.length === 0 && <p>No members or pending invitations.</p>}
          {members.data && members.data.length > 0 && (
            <ul className="grid gap-2">
              {members.data.map((member) => (
                <li key={member.id} className="grid gap-1">
                  <span className="break-all">{member.email}</span>
                  <span>{member.pending ? "Invitation pending" : member.writable ? "Read and write" : "Read only"}</span>
                  <Button variant="outline" className="justify-self-start" disabled={pending}
                    onClick={() => {
                      if (window.confirm(`Revoke access for ${member.email}?`)) {
                        void change("revoke", member.email);
                      }
                    }}>
                    Revoke access
                  </Button>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </details>
  );
}

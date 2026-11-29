import { useId, useRef, useState, type FormEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/select";
import { toast } from "@/components/ui/toast";
import { loadMembers, updateDrive } from "../api/drives";

export function DriveAccess({ drive }: { drive: string }) {
  const id = useId();
  const dialog = useRef<HTMLDialogElement>(null);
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
    if (await change("invite", String(values.get("email") ?? "").trim(), values.get("access") === "edit")) {
      form.reset();
      toast.add({ title: "Invitation created" });
    }
  }

  return (
    <>
      <Button type="button" variant="outline" className="justify-self-start" onClick={() => {
        setError("");
        dialog.current?.showModal();
        setOpen(true);
      }}>Share drive</Button>
      <dialog
        ref={dialog}
        aria-labelledby={`${id}-title`}
        onClose={() => setOpen(false)}
        className="fixed inset-0 m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-lg overflow-auto overscroll-contain rounded-xl border bg-card p-5 text-card-foreground shadow-lg backdrop:bg-black/40 sm:p-6"
      >
        <div className="grid gap-5">
          <header className="flex items-start justify-between gap-4">
            <div className="min-w-0">
              <h2 id={`${id}-title`} className="break-words text-lg font-semibold">Share {drive}</h2>
              <p className="mt-1 text-sm text-muted-foreground">Invite someone with a FreeSync account on this server.</p>
            </div>
            <Button type="button" variant="ghost" onClick={() => dialog.current?.close()}>Close</Button>
          </header>
          <form onSubmit={invite}>
            <fieldset disabled={pending} className="grid min-w-0 gap-2">
              <Field>
                <FieldLabel htmlFor={id}>Account email</FieldLabel>
                <Input id={id} name="email" type="email" required />
              </Field>
              <Field>
                <FieldLabel htmlFor={`${id}-access`}>Access</FieldLabel>
                <NativeSelect id={`${id}-access`} name="access" defaultValue="view">
                  <NativeSelectOption value="view">Can view</NativeSelectOption>
                  <NativeSelectOption value="edit">Can edit</NativeSelectOption>
                </NativeSelect>
              </Field>
              <Button type="submit" className="justify-self-start">{pending ? "Saving…" : "Invite"}</Button>
            </fieldset>
          </form>
          {error && <FieldError>{error}</FieldError>}
          {open && <section className="grid gap-3 border-t pt-4" aria-labelledby={`${id}-people`}>
            <h3 id={`${id}-people`} className="text-sm font-semibold">People with access</h3>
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
          </section>}
        </div>
      </dialog>
    </>
  );
}

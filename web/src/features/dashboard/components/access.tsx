import { Copy, Link2, Link2Off, RefreshCw, Share2, UserMinus, X } from "lucide-react";
import { QUERY_KEYS } from "@/utils/constants";
import { useId, useRef, useState, type FormEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/select";
import { toast } from "@/components/ui/toast";
import { createInviteLink, loadInviteLinks, loadMembers, revokeInviteLink, updateDrive } from "../api/drives";

export function DriveAccess({ drive }: { drive: string }) {
  const id = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const [open, setOpen] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [link, setLink] = useState("");
  const members = useQuery({
    queryKey: [...QUERY_KEYS.members, drive],
    queryFn: ({ signal }) => loadMembers(drive, signal),
    enabled: open,
    gcTime: 0,
  });

  const invitations = useQuery({
    queryKey: [...QUERY_KEYS.inviteLinks, drive],
    queryFn: ({ signal }) => loadInviteLinks(drive, signal),
    enabled: open,
    gcTime: 0,
  });

  async function revoke(email: string, linked: boolean) {
    if (!window.confirm(linked ? `Cancel the invitation for ${email}?` : `Revoke access for ${email}?`)) return;
    setPending(true);
    setError("");
    try {
      if (linked) {
        await revokeInviteLink(drive, email);
        setLink("");
        await invitations.refetch();
      } else {
        await updateDrive(drive, "revoke", { email });
        await Promise.all([members.refetch(), invitations.refetch()]);
      }
    } catch {
      setError("Couldn’t remove access. Try again.");
    } finally {
      setPending(false);
    }
  }

  async function invite(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const values = new FormData(form);
    setPending(true);
    setError("");
    try {
      setLink(await createInviteLink(drive, String(values.get("email") ?? "").trim(), values.get("access") === "edit"));
      form.reset();
      await invitations.refetch();
    } catch {
      setError("Couldn’t create an invitation link. Check the email address and try again.");
    } finally {
      setPending(false);
    }
  }

  async function copyLink() {
    try {
      await navigator.clipboard.writeText(link);
      toast.add({ title: "Invitation link copied" });
    } catch {
      setError("Couldn’t copy automatically. Select the link and copy it.");
    }
  }

  return (
    <>
      <Button type="button" variant="outline" className="justify-self-start" onClick={() => {
        setError("");
        setLink("");
        dialog.current?.showModal();
        setOpen(true);
      }}><Share2 aria-hidden="true" data-icon="inline-start" /> Share drive</Button>
      <dialog
        ref={dialog}
        aria-labelledby={`${id}-title`}
        onClose={() => { setOpen(false); setLink(""); }}
        className="fixed inset-0 m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-lg overflow-auto overscroll-contain rounded-xl border bg-card p-5 text-card-foreground shadow-lg backdrop:bg-black/40 sm:p-6"
      >
        <div className="grid gap-5">
          <header className="flex items-start justify-between gap-4">
            <div className="min-w-0">
              <h2 id={`${id}-title`} className="break-words text-lg font-semibold">Share {drive}</h2>
              <p className="mt-1 text-sm text-muted-foreground">Create an invite link and send it to the person you want to share with.</p>
            </div>
            <Button type="button" variant="ghost" onClick={() => dialog.current?.close()}><X aria-hidden="true" data-icon="inline-start" /> Close</Button>
          </header>
          <form onSubmit={invite}>
            <fieldset disabled={pending} className="grid min-w-0 gap-2">
              <Field>
                <FieldLabel htmlFor={id}>Invitee email</FieldLabel>
                <Input id={id} name="email" type="email" required />
              </Field>
              <Field>
                <FieldLabel htmlFor={`${id}-access`}>Access</FieldLabel>
                <NativeSelect id={`${id}-access`} name="access" defaultValue="view">
                  <NativeSelectOption value="view">Can view</NativeSelectOption>
                  <NativeSelectOption value="edit">Can edit</NativeSelectOption>
                </NativeSelect>
              </Field>
              <Button type="submit" className="justify-self-start"><Link2 aria-hidden="true" data-icon="inline-start" /> {pending ? "Saving…" : "Create invite link"}</Button>
            </fieldset>
          </form>
          {link && (
            <Field>
              <FieldLabel htmlFor={`${id}-link`}>Invitation link</FieldLabel>
              <Input id={`${id}-link`} value={link} readOnly onFocus={(event) => event.currentTarget.select()} />
              <Button type="button" variant="outline" className="self-start" onClick={() => void copyLink()}><Copy aria-hidden="true" data-icon="inline-start" /> Copy link</Button>
              <p className="text-sm text-muted-foreground">Send this link to the invitee. It expires in 7 days and can be used once.</p>
            </Field>
          )}
          {error && <FieldError>{error}</FieldError>}
          {open && <section className="grid gap-3 border-t pt-4" aria-labelledby={`${id}-people`}>
            <h3 id={`${id}-people`} className="text-sm font-semibold">People with access</h3>
            {members.isPending && <p role="status">Loading members…</p>}
            {members.isError && <Button variant="outline" onClick={() => void members.refetch()}><RefreshCw aria-hidden="true" data-icon="inline-start" /> Retry loading members</Button>}
            {members.data?.length === 0 && <p>No members yet.</p>}
            {members.data && members.data.length > 0 && (
              <ul className="grid gap-2">
                {members.data.map((member) => (
                  <li key={member.id} className="grid gap-1">
                    <span className="break-all">{member.email}</span>
                    <span>{member.pending ? "Invitation pending" : member.writable ? "Read and write" : "Read only"}</span>
                    <Button variant="outline" className="justify-self-start" disabled={pending}
                      onClick={() => void revoke(member.email, false)}>
                      <UserMinus aria-hidden="true" data-icon="inline-start" />
                      Revoke access
                    </Button>
                  </li>
                ))}
              </ul>
            )}
          </section>}
          {open && (
            <section className="grid gap-3 border-t pt-4" aria-labelledby={`${id}-invites`}>
              <h3 id={`${id}-invites`} className="text-sm font-semibold">Invite links</h3>
              {invitations.isPending && <p role="status">Loading invitations…</p>}
              {invitations.isError && <Button variant="outline" onClick={() => void invitations.refetch()}><RefreshCw aria-hidden="true" data-icon="inline-start" /> Retry loading invitations</Button>}
              {invitations.data?.length === 0 && <p>No active invite links.</p>}
              {invitations.data?.map(({ email, writable }) => (
                <div key={email} className="grid gap-1">
                  <span className="break-all">{email}</span>
                  <span>{writable ? "Can edit" : "Can view"}</span>
                  <Button type="button" variant="outline" disabled={pending} className="justify-self-start" onClick={() => void revoke(email, true)}><Link2Off aria-hidden="true" data-icon="inline-start" /> Cancel invitation</Button>
                </div>
              ))}
            </section>
          )}
        </div>
      </dialog>
    </>
  );
}

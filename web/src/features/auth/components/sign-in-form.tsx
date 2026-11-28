import { Field, FieldLabel, FieldGroup, FieldError } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Button } from "@/components/ui/button"
import { useState, type FormEvent } from "react"
import { toast } from "@/components/ui/toast"
import { signIn } from "../api/session"

export function SignInForm({ onSuccess }: { onSuccess: () => void }) {
  const [pending, setPending] = useState(false)
  const [error, setError] = useState("")

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending) return
    const data = new FormData(event.currentTarget)
    setPending(true)
    setError("")
    try {
      const signedIn = await signIn(String(data.get("email")), String(data.get("password")))
      if (!signedIn) {
        setError("Check your email and password, then try again.")
        return
      }
      toast.add({ title: "Signed in" })
      onSuccess()
    } catch {
      setError("Couldn’t sign in. Try again in a moment.")
    } finally {
      setPending(false)
    }
  }

  return (
    <form onSubmit={submit} className="flex max-w-sm flex-col gap-4">
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="sign-in-email">Email</FieldLabel>
          <Input id="sign-in-email" name="email" type="email" autoComplete="username" required />
        </Field>
        <Field>
          <FieldLabel htmlFor="sign-in-password">Password</FieldLabel>
          <Input id="sign-in-password" name="password" type="password" autoComplete="current-password" required />
        </Field>
        {error && <FieldError>{error}</FieldError>}
      </FieldGroup>
      <Button className="self-start" type="submit" disabled={pending}>{pending ? "Signing in…" : "Sign in"}</Button>
    </form>
  )
}

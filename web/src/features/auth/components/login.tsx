import { LogIn } from "lucide-react";
import { useForm, type SubmitHandler } from "react-hook-form"
import { Button } from "@/components/ui/button"
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { toast } from "@/components/ui/toast"
import { useSignIn } from "../hooks/session"

type SignInValues = { email: string; password: string }

export function SignInForm({ onSuccess }: { onSuccess: () => void }) {
  const { mutateAsync: signIn, reset: resetMutation } = useSignIn()
  const { register, handleSubmit, setError, formState: { errors, isSubmitting } } = useForm<SignInValues>({
    defaultValues: { email: "", password: "" },
  })

  const submit: SubmitHandler<SignInValues> = async (credentials) => {
    try {
      const signedIn = await signIn(credentials)
      if (!signedIn) {
        setError("root", { message: "Check your email and password, then try again." })
        return
      }
      toast.add({ title: "Signed in" })
      onSuccess()
    } catch {
      setError("root", { message: "Couldn’t sign in. Try again in a moment." })
    } finally {
      resetMutation()
    }
  }

  return (
    <form noValidate onSubmit={handleSubmit(submit)} className="flex max-w-sm flex-col gap-4">
      <FieldGroup>
        <Field data-invalid={Boolean(errors.email)}>
          <FieldLabel htmlFor="sign-in-email">Email</FieldLabel>
          <Input
            id="sign-in-email"
            type="email"
            autoComplete="username"
            required
            aria-invalid={Boolean(errors.email)}
            aria-describedby={errors.email ? "sign-in-email-error" : undefined}
            {...register("email", {
              setValueAs: (value: string) => value.trim(),
              required: "Enter your email address.",
              pattern: { value: /^[^\s@]+@[^\s@]+$/, message: "Enter a valid email address." },
            })}
          />
          {errors.email && <FieldError id="sign-in-email-error">{errors.email.message}</FieldError>}
        </Field>
        <Field data-invalid={Boolean(errors.password)}>
          <FieldLabel htmlFor="sign-in-password">Password</FieldLabel>
          <Input
            id="sign-in-password"
            type="password"
            autoComplete="current-password"
            required
            aria-invalid={Boolean(errors.password)}
            aria-describedby={errors.password ? "sign-in-password-error" : undefined}
            {...register("password", { required: "Enter your password." })}
          />
          {errors.password && <FieldError id="sign-in-password-error">{errors.password.message}</FieldError>}
        </Field>
        {errors.root && <FieldError>{errors.root.message}</FieldError>}
      </FieldGroup>
      <Button className="self-start" type="submit" disabled={isSubmitting}><LogIn aria-hidden="true" data-icon="inline-start" /> {isSubmitting ? "Signing in…" : "Sign in"}</Button>
    </form>
  )
}

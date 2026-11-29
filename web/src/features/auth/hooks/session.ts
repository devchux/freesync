import { useMutation } from "@tanstack/react-query"
import { signIn, signOut } from "../api/session"

export function useSignIn() {
  return useMutation({ mutationFn: signIn, gcTime: 0 })
}

export function useSignOut() {
  return useMutation({ mutationFn: signOut })
}

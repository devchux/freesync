import { isAxiosError } from "axios"
import { api } from "@/lib/axios"

type Credentials = { email: string; password: string }

export async function signIn(credentials: Credentials) {
  try {
    await api.post("/auth/login", credentials)
    return true
  } catch (error) {
    if (isAxiosError(error) && error.response?.status === 401) return false
    throw new Error("Couldn’t sign in. Try again in a moment.")
  }
}

export async function signOut() {
  await api.post("/auth/logout")
}

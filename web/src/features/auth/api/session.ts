export async function signIn(email: string, password: string) {
  const response = await fetch("/auth/login", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ email, password }),
  })
  if (response.status === 401) return false
  if (!response.ok) throw new Error("Sign-in request failed")
  return true
}

export async function signOut() {
  const response = await fetch("/auth/logout", { method: "POST" })
  if (!response.ok) throw new Error("Sign-out request failed")
}

import type { ReactNode } from "react"
import { Toaster } from "@/components/ui/toast"

export function AppProviders({ children }: { children: ReactNode }) {
  return <Toaster timeout={6000}>{children}</Toaster>
}

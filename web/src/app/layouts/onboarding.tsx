import type { ReactNode } from "react"
import mark from "@/assets/mark/black.png"

export function OnboardingLayout({ children }: { children: ReactNode }) {
  return (
    <div className="min-h-screen bg-background text-foreground">
      <header className="border-b px-5 py-3 sm:px-8">
        <div className="flex min-h-10 items-center gap-2.5 text-lg font-semibold tracking-tight">
          <img src={mark} alt="" className="size-7 object-contain" />
          FreeSync
        </div>
      </header>
      <main className="mx-auto w-full max-w-lg px-5 pb-12 pt-10 sm:px-8 sm:pt-20">
        {children}
      </main>
    </div>
  )
}

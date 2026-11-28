import type { ReactNode } from "react"
import mark from "@/assets/freesync-mark-black.png"

export function DashboardLayout({ navigation, children }: { navigation?: ReactNode; children: ReactNode }) {
  return (
    <div className="min-h-screen bg-background text-foreground md:grid md:grid-cols-[15rem_minmax(0,1fr)]">
      <aside className="border-b bg-sidebar px-4 py-5 md:border-e md:border-b-0">
        <a href="/" className="inline-flex min-h-10 items-center gap-2 rounded-lg px-3 font-semibold">
          <img src={mark} alt="" className="size-5 object-contain" /> FreeSync
        </a>
        {navigation && <nav aria-label="Dashboard" className="mt-5 flex flex-col gap-1 text-sm">{navigation}</nav>}
      </aside>
      <main className="mx-auto flex w-full max-w-5xl min-w-0 flex-col gap-6 px-4 py-8 sm:px-8 md:py-12">{children}</main>
    </div>
  )
}

import type { ReactNode } from "react"
import mark from "@/assets/freesync-mark-black.png"

export function DashboardLayout({ navigation, title, children }: { navigation?: ReactNode; title?: string; children: ReactNode }) {
  return (
    <div className="dashboard-shell">
      <a href="#dashboard-main" className="dashboard-skip">Skip to content</a>
      <aside className="dashboard-sidebar">
        <a href="/" className="dashboard-brand">
          <img src={mark} alt="" className="size-7 object-contain" /> FreeSync
        </a>
        {navigation && <nav aria-label="Dashboard" className="dashboard-nav">{navigation}</nav>}
      </aside>
      <div className="dashboard-workspace">
        <header className="dashboard-topbar">{title ?? "Dashboard"}</header>
        <main id="dashboard-main" tabIndex={-1} className="dashboard-main">{children}</main>
      </div>
    </div>
  )
}

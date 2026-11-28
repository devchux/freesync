import { Button } from "@/components/ui/button"
import { Terminal } from "lucide-react"
import { Card } from "@/components/ui/card"
import { StatusMessage } from "@/components/ui/status-message"
import { useDashboardMode, modes, Workspace, type Mode } from "@/features/dashboard"
import { DashboardLayout } from "./layouts/dashboard-layout"

function DashboardNavigation({ mode }: { mode: Mode }) {
  const { icon: Icon } = modes[mode]
  const direct = mode === "direct"
  return (
    <>
      <a href="#inventory" className="dashboard-link"><Icon aria-hidden="true" className="size-4 shrink-0" />{direct ? "Storage overview" : "Drive overview"}</a>
      <a href="#setup" className="dashboard-link"><Terminal aria-hidden="true" className="size-4 shrink-0" />Mount setup</a>
    </>
  )
}

export function App() {
  const { data: mode, isError: failed, refetch } = useDashboardMode()

  return (
    <DashboardLayout title={mode && modes[mode].title} navigation={mode && <DashboardNavigation mode={mode} />}>
      {mode ? <Workspace mode={mode} /> : <>
        <h1 className="text-3xl font-semibold tracking-tight">Dashboard</h1>
        <Card>
          <StatusMessage title={failed ? "Couldn’t load the dashboard" : "Loading dashboard…"} error={failed} loading={!failed}>
            {failed && "Retry to reconnect to FreeSync."}
          </StatusMessage>
          {failed && <Button className="self-center" onClick={() => void refetch()}>Retry</Button>}
        </Card>
      </>}
    </DashboardLayout>
  )
}

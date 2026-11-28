import { Button } from "@/components/ui/button"
import { Terminal } from "lucide-react"
import { useEffect, useState } from "react"
import { Card } from "@/components/ui/card"
import { StatusMessage } from "@/components/ui/status-message"
import { loadMode, modes, Workspace, type Mode } from "@/features/dashboard"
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
  const [mode, setMode] = useState<Mode>()
  const [failed, setFailed] = useState(false)
  const [retry, setRetry] = useState(0)

  useEffect(() => {
    const request = new AbortController()
    async function load() {
      try {
        const mode = await loadMode(request.signal)
        if (!request.signal.aborted) setMode(mode)
      } catch {
        if (!request.signal.aborted) setFailed(true)
      }
    }
    void load()
    return () => request.abort()
  }, [retry])

  function retryLoad() {
    setFailed(false)
    setRetry((current) => current + 1)
  }

  return (
    <DashboardLayout title={mode && modes[mode].title} navigation={mode && <DashboardNavigation mode={mode} />}>
      {mode ? <Workspace mode={mode} /> : <>
        <h1 className="text-3xl font-semibold tracking-tight">Dashboard</h1>
        <Card>
          <StatusMessage title={failed ? "Couldn’t load the dashboard" : "Loading dashboard…"} error={failed} loading={!failed}>
            {failed && "Retry to reconnect to FreeSync."}
          </StatusMessage>
          {failed && <Button className="self-center" onClick={retryLoad}>Retry</Button>}
        </Card>
      </>}
    </DashboardLayout>
  )
}

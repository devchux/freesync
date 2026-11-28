import { createRoot } from "react-dom/client"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import "./index.css"

function Dashboard() {
  return (
    <div className="min-h-screen bg-background text-foreground">
      <header className="border-b">
        <div className="mx-auto max-w-5xl px-6 py-4 text-sm font-semibold">
          Freesync
        </div>
      </header>
      <main className="mx-auto flex max-w-5xl flex-col gap-6 px-6 py-12">
        <h1 className="text-3xl font-semibold tracking-tight">Storage dashboard</h1>
        <div className="grid gap-4 sm:grid-cols-2">
          <Card>
            <CardHeader>
              <CardTitle>Direct storage</CardTitle>
              <CardDescription>
                Run <code>freesync storage setup</code> to connect a provider, then{" "}
                <code>freesync storage mount</code> to open it as a local drive.
              </CardDescription>
            </CardHeader>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>Managed drives</CardTitle>
              <CardDescription>
                Run <code>freesync managed serve</code> to start the shared-drive
                server.
              </CardDescription>
            </CardHeader>
          </Card>
        </div>
      </main>
    </div>
  )
}

const root = document.getElementById("root")
if (root) {
  createRoot(root).render(<Dashboard />)
}

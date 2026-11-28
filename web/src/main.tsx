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
        <h1 className="text-3xl font-semibold tracking-tight">Drives</h1>
        <Card>
          <CardHeader>
            <CardTitle>Connect a drive</CardTitle>
            <CardDescription className="space-y-2">
              <p>Run <code>freesync drive setup</code> to connect existing provider storage.</p>
              <p>For a shared drive, run <code>freesync drive setup --backend managed --server URL --drive NAME --email ADDRESS</code>.</p>
              <p>Run <code>freesync drive mount</code> to open the configured drive.</p>
            </CardDescription>
          </CardHeader>
        </Card>
      </main>
    </div>
  )
}

const root = document.getElementById("root")
if (root) {
  createRoot(root).render(<Dashboard />)
}

import { Field, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Button } from "@/components/ui/button"
import { useLocation } from "react-router-dom"
import { useState } from "react"
import { toast } from "@/components/ui/toast"
import { ChevronDown, RefreshCw } from "lucide-react"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { StatusMessage } from "@/components/ui/status"
import { useSignOut } from "@/features/auth"
import { useManagedDrives } from "@/features/dashboard/hooks/drives"
import { InventoryTable } from "@/features/dashboard/components/inventory"
import { CreateDrive } from "@/features/dashboard/components/create"
import { MountCommands } from "@/features/dashboard/components/commands"

export function ManagedDrivesPage() {
  const { inventory, refresh, markSignedOut } = useManagedDrives()
  const { state } = useLocation()
  const [query, setQuery] = useState(typeof state?.drive === "string" ? state.drive : "")
  const { mutateAsync: signOut, isPending: signingOut } = useSignOut()
  async function handleSignOut() {
    try {
      await signOut()
      setQuery("")
      await markSignedOut()
      toast.add({ title: "Signed out" })
    } catch {
      toast.add({ title: "Couldn’t sign out", description: "Try again in a moment." })
    }
  }

  const rows = inventory.state === "ready" ? inventory.rows : []
  const filtered = rows.filter((row) => row.name.toLowerCase().includes(query.trim().toLowerCase()))

  return (
    <>
      <header className="dashboard-heading" data-enter>
        <h1>Shared drives</h1>
        {inventory.state === "ready" && (
          <Button variant="outline" onClick={() => void handleSignOut()} disabled={signingOut}>
            {signingOut ? "Signing out…" : "Sign out"}
          </Button>
        )}
      </header>

      {inventory.state === "ready" && (
        <div className="dashboard-summary">
          <Card className="dashboard-summary-card">
            <CardHeader>
              <CardDescription>Available drives</CardDescription>
              <CardTitle>{rows.filter((row) => row.status === "Available").length}</CardTitle>
            </CardHeader>
          </Card>
          <Card className="dashboard-summary-card">
            <CardHeader>
              <CardDescription>Pending invitations</CardDescription>
              <CardTitle>{rows.filter((row) => row.status === "Invitation pending").length}</CardTitle>
            </CardHeader>
          </Card>
        </div>
      )}

      <div className="grid gap-5">
        <section id="inventory" aria-labelledby="inventory-heading" className="min-w-0 scroll-mt-5">
          <Card className="dashboard-panel">
            <CardHeader>
              <CardTitle><h2 id="inventory-heading" className="dashboard-panel-title">Drives and invitations</h2></CardTitle>
              <CardDescription>Drives you own, can access, or have been invited to.</CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-3">
              {inventory.state === "ready" && <CreateDrive onCreated={() => void refresh()} />}
              <div className="flex flex-wrap items-end justify-between gap-3">
                {rows.length > 0 && (
                  <Field className="w-auto"><FieldLabel htmlFor="inventory-filter">Filter drives</FieldLabel>
                    <Input id="inventory-filter" type="search" value={query} onChange={(event) => setQuery(event.target.value)} />
                  </Field>
                )}
                <Button variant="outline" className="ml-auto" type="button" onClick={() => void refresh()} disabled={inventory.state === "loading" || signingOut}>
                  <RefreshCw aria-hidden="true" data-icon="inline-start" />{inventory.state === "error" ? "Retry" : "Refresh"}
                </Button>
              </div>
              <div className="overflow-hidden rounded-lg border" aria-busy={inventory.state === "loading"}>
                {inventory.state === "loading" && <StatusMessage loading title="Loading…" />}
                {inventory.state === "error" && <StatusMessage title="Couldn’t load the overview" error>Select Retry to check again.</StatusMessage>}
                {inventory.state === "ready" && (
                  filtered.length > 0 ? <InventoryTable rows={filtered} onChanged={() => void refresh()} /> :
                  rows.length > 0 ? <StatusMessage title="No matches">Change or clear the filter.</StatusMessage> :
                  <StatusMessage title="No drives or invitations">Create a shared drive or ask an owner to invite the email address you signed in with.</StatusMessage>
                )}
              </div>
            </CardContent>
          </Card>
        </section>

        <details className="group rounded-lg border">
          <summary className="flex min-h-11 cursor-pointer list-none items-center justify-between gap-3 px-4 py-2 text-sm font-medium [&::-webkit-details-marker]:hidden">
            Mounting help
            <ChevronDown aria-hidden="true" className="size-4 shrink-0 group-open:rotate-180" />
          </summary>
          <div className="grid gap-3 px-4 pb-4 text-sm">
            <p className="text-muted-foreground">If your local dashboard uses a custom port, open it and choose Mount shared drive. To mount from the terminal, use these commands.</p>
            <MountCommands />
          </div>
        </details>
      </div>
    </>
  )
}

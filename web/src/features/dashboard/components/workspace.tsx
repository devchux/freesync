import { Field, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Button } from "@/components/ui/button"
import { useState } from "react"
import { toast } from "@/components/ui/toast"
import { RefreshCw, Terminal } from "lucide-react"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { StatusMessage } from "@/components/ui/status-message"
import { SignInForm, useSignOut } from "@/features/auth"
import { useInventory } from "../hooks/use-inventory"
import { modes } from "../modes"
import type { Mode } from "../types"
import { DirectStorageSetup } from "./direct-storage-setup"
import { InventoryTable } from "./inventory-table"
import { MountCommands } from "./mount-commands"

export function Workspace({ mode }: { mode: Mode }) {
  const { inventory, refresh, markSignedOut } = useInventory(mode)
  const [query, setQuery] = useState("")
  const { mutateAsync: signOut, isPending: signingOut } = useSignOut()
  const direct = mode === "direct"
  const { description } = modes[mode]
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
        <div>
          <h1>{direct ? "Storage overview" : "Drive overview"}</h1>
          <p>{description}</p>
        </div>
        {!direct && inventory.state === "ready" && (
          <Button variant="outline" onClick={() => void handleSignOut()} disabled={signingOut}>
            {signingOut ? "Signing out…" : "Sign out"}
          </Button>
        )}
      </header>

      {inventory.state === "ready" && (
        <div className="dashboard-summary">
          {direct ? (
            <Card className="dashboard-summary-card">
              <CardHeader>
                <CardDescription>Configured provider</CardDescription>
                <CardTitle>{rows[0]?.name ?? "None configured"}</CardTitle>
              </CardHeader>
            </Card>
          ) : (
            <>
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
            </>
          )}
        </div>
      )}

      <div className="dashboard-panels">
        <section id="inventory" aria-labelledby="inventory-heading" className="min-w-0 scroll-mt-5">
          <Card className="dashboard-panel">
            <CardHeader>
              <CardTitle><h2 id="inventory-heading" className="dashboard-panel-title">{direct ? "Storage connection" : "Drives and invitations"}</h2></CardTitle>
              <CardDescription>{direct ? "The provider configured on this computer." : "Drives you own, can access, or have been invited to."}</CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-3">
              {inventory.state === "signed-out" ? <SignInForm onSuccess={refresh} /> : (
                <>
                  <div className="flex flex-wrap items-end justify-between gap-3">
                    {rows.length > 0 && (
                      <Field className="w-auto"><FieldLabel htmlFor="inventory-filter">{direct ? "Filter providers" : "Filter drives"}</FieldLabel>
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
                      filtered.length > 0 ? <InventoryTable rows={filtered} direct={direct} /> :
                      rows.length > 0 ? <StatusMessage title="No matches">Change or clear the filter.</StatusMessage> :
                      direct ? <StatusMessage title="No provider configured">Follow Mount setup to connect your storage, then refresh.</StatusMessage> :
                      <StatusMessage title="No drives or invitations">Ask a drive owner to invite the email address you signed in with.</StatusMessage>
                    )}
                  </div>
                </>
              )}
            </CardContent>
          </Card>
        </section>

        <section id="setup" aria-labelledby="setup-heading" className="min-w-0 scroll-mt-5">
          <Card className="dashboard-panel">
            <CardHeader>
              <CardTitle><h2 id="setup-heading" className="dashboard-panel-title"><Terminal aria-hidden="true" className="size-5" />Mount setup</h2></CardTitle>
              <CardDescription>{direct ? "Test your provider connection and mount it on this computer." : "Replace URL, NAME, and ADDRESS with your server URL, drive name, and account email."}</CardDescription>
            </CardHeader>
            <CardContent>{direct ? <DirectStorageSetup /> : <MountCommands direct={false} />}</CardContent>
          </Card>
        </section>
      </div>
    </>
  )
}

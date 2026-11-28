import { Field, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Button } from "@/components/ui/button"
import { useState } from "react"
import { toast } from "@/components/ui/toast"
import { RefreshCw } from "lucide-react"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { StatusMessage } from "@/components/ui/status-message"
import { SignInForm, signOut } from "@/features/auth"
import { useInventory } from "../hooks/use-inventory"
import { modes } from "../modes"
import type { Mode } from "../types"
import { InventoryTable } from "./inventory-table"
import { MountCommands } from "./mount-commands"

export function Workspace({ mode }: { mode: Mode }) {
  const { inventory, refresh, setInventory } = useInventory(mode)
  const [query, setQuery] = useState("")
  const [signingOut, setSigningOut] = useState(false)
  const direct = mode === "direct"
  const { title, description } = modes[mode]
  async function handleSignOut() {
    setSigningOut(true)
    try {
      await signOut()
      setQuery("")
      setInventory({ state: "signed-out" })
      toast.add({ title: "Signed out" })
    } catch {
      toast.add({ title: "Couldn’t sign out", description: "Try again in a moment." })
    } finally {
      setSigningOut(false)
    }
  }

  const rows = inventory.state === "ready" ? inventory.rows : []
  const filtered = rows.filter((row) => row.name.toLowerCase().includes(query.trim().toLowerCase()))

  return (
    <>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="flex flex-col gap-2">
          <h1 className="text-3xl font-semibold tracking-tight sm:text-4xl">{title}</h1>
          <p className="text-sm text-muted-foreground">{description}</p>
        </div>
        {!direct && inventory.state === "ready" && (
          <Button variant="outline" onClick={() => void handleSignOut()} disabled={signingOut}>{signingOut ? "Signing out…" : "Sign out"}</Button>
        )}
      </div>

      <section id="inventory" aria-labelledby="inventory-heading">
        <Card>
          <CardHeader className="border-b">
            <CardTitle><h2 id="inventory-heading">{direct ? "Storage connection" : "Drives and invitations"}</h2></CardTitle>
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
                  <Button variant="outline" className="ml-auto" type="button" onClick={refresh} disabled={inventory.state === "loading" || signingOut}>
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

      <section id="setup" aria-labelledby="setup-heading">
        <Card>
          <CardHeader>
            <CardTitle><h2 id="setup-heading">Mount setup</h2></CardTitle>
            <CardDescription>{direct ? "Run these commands on the computer where you want to mount your storage." : "Replace URL, NAME, and ADDRESS with your server URL, drive name, and account email."}</CardDescription>
          </CardHeader>
          <CardContent><MountCommands direct={direct} /></CardContent>
        </Card>
      </section>
    </>
  )
}

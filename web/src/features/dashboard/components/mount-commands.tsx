import { Copy } from "lucide-react"
import { Button } from "@/components/ui/button"
import { toast } from "@/components/ui/toast"

export function MountCommands({ direct }: { direct: boolean }) {
  const setup = direct ? "freesync drive setup" : "freesync drive setup --backend managed --server URL --drive NAME --email ADDRESS"

  async function copy(command: string) {
    try {
      await navigator.clipboard.writeText(command)
      toast.add({ title: "Command copied" })
    } catch {
      toast.add({ title: "Couldn’t copy command", description: "Select the command and copy it manually." })
    }
  }

  return (
    <ol className="flex flex-col gap-4">
      {[{ label: "Set up the connection", command: setup }, { label: "Mount the drive", command: "freesync drive mount" }].map(({ label, command }) => (
        <li className="flex flex-col gap-2" key={label}>
          <p className="font-medium">{label}</p>
          <div className="dashboard-command">
            <code className="min-w-0 [overflow-wrap:anywhere]">{command}</code>
            <Button variant="secondary" aria-label={`Copy command to ${label.toLowerCase()}`} onClick={() => void copy(command)}><Copy aria-hidden="true" data-icon="inline-start" />Copy</Button>
          </div>
        </li>
      ))}
    </ol>
  )
}

import { HardDrive, Layers3 } from "lucide-react"

export const modes = {
  direct: { title: "Direct storage", description: "Open existing storage in place from this computer.", icon: HardDrive },
  managed: { title: "Managed drives", description: "Access shared drives on this FreeSync server.", icon: Layers3 },
}

import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import type { Row } from "../types"

export function InventoryTable({ rows, direct }: { rows: Row[]; direct: boolean }) {
  return (
    <Table className="w-full table-fixed text-start text-sm">
      <TableCaption className="sr-only">{direct ? "Configured storage" : "Drives and invitations"}</TableCaption>
      <TableHeader className="bg-muted text-muted-foreground">
        <TableRow>
          <TableHead scope="col" className="w-2/5 p-3 text-start font-medium">{direct ? "Provider" : "Drive"}</TableHead>
          <TableHead scope="col" className="p-3 text-start font-medium">Access</TableHead>
          <TableHead scope="col" className="p-3 text-start font-medium">Status</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row) => (
          <TableRow key={row.name} className="border-t align-top">
            <TableHead scope="row" className="p-3 text-start font-medium [overflow-wrap:anywhere]">{row.name}</TableHead>
            <TableCell className="p-3 whitespace-normal">{row.access}</TableCell>
            <TableCell className="p-3 whitespace-normal">{row.status}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

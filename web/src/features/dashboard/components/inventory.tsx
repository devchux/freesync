import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { DriveActions } from "./actions"
import type { Row } from "../types"

export function InventoryTable({ rows, onChanged }: { rows: Row[]; onChanged: () => void }) {
  return (
    <Table className="w-full text-start text-sm">
      <TableCaption className="sr-only">Drives and invitations</TableCaption>
      <TableHeader className="bg-muted text-muted-foreground">
        <TableRow>
          <TableHead scope="col" className="w-2/5 p-3 text-start font-medium">Drive</TableHead>
          <TableHead scope="col" className="p-3 text-start font-medium">Access</TableHead>
          <TableHead scope="col" className="p-3 text-start font-medium">Status</TableHead>
          <TableHead scope="col" className="p-3 text-start font-medium">Actions</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row) => (
          <TableRow key={row.name} className="border-t align-top">
            <TableHead scope="row" className="p-3 text-start font-medium [overflow-wrap:anywhere]">{row.name}</TableHead>
            <TableCell className="p-3 whitespace-normal">{row.access}</TableCell>
            <TableCell className="p-3 whitespace-normal">{row.status}</TableCell>
            <TableCell className="p-3 whitespace-normal"><DriveActions drive={row} onChanged={onChanged} /></TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

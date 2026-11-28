import { useQuery, useQueryClient } from "@tanstack/react-query"
import { loadInventory } from "../api/dashboard"
import type { Inventory, Mode } from "../types"

export const inventoryKey = (mode: Mode) => ["dashboard", "inventory", mode] as const

export function useInventory(mode: Mode) {
  const client = useQueryClient()
  const queryKey = inventoryKey(mode)
  const query = useQuery({ queryKey, queryFn: ({ signal }) => loadInventory(mode, signal) })
  const inventory: Inventory = query.isFetching
    ? { state: "loading" }
    : query.isError ? { state: "error" } : query.data ?? { state: "loading" }

  async function markSignedOut() {
    await client.cancelQueries({ queryKey })
    client.setQueryData<Inventory>(queryKey, { state: "signed-out" })
  }

  return { inventory, refresh: query.refetch, markSignedOut }
}

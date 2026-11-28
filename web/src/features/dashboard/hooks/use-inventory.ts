import { useEffect, useState } from "react"
import { loadInventory } from "../api/dashboard"
import type { Inventory, Mode } from "../types"

export function useInventory(mode: Mode) {
  const [inventory, setInventory] = useState<Inventory>({ state: "loading" })
  const [reload, setReload] = useState(0)

  const refresh = () => {
    setInventory({ state: "loading" })
    setReload((current) => current + 1)
  }

  useEffect(() => {
    const request = new AbortController()
    loadInventory(mode, request.signal).then((result) => {
      if (!request.signal.aborted) setInventory(result)
    }).catch(() => {
      if (!request.signal.aborted) setInventory({ state: "error" })
    })
    return () => request.abort()
  }, [mode, reload])

  return { inventory, refresh, setInventory }
}

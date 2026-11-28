import { useQuery } from "@tanstack/react-query"
import { loadMode } from "../api/dashboard"

export function useDashboardMode() {
  return useQuery({
    queryKey: ["dashboard", "mode"],
    queryFn: ({ signal }) => loadMode(signal),
    staleTime: Infinity,
  })
}

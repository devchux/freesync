import { QUERY_KEYS } from "@/utils/constants"
import { useQuery } from "@tanstack/react-query"
import { loadMode } from "../api/dashboard"

export function useDashboardMode() {
  return useQuery({
    queryKey: QUERY_KEYS.mode,
    queryFn: ({ signal }) => loadMode(signal),
    staleTime: Infinity,
  })
}

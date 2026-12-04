import { useMutation, useQuery } from "@tanstack/react-query";
import { QUERY_KEYS } from "@/utils/constants";
import { loadConnections, saveConnection } from "../api/storage";

export function useDirectConnections() {
  return useQuery({
    queryKey: QUERY_KEYS.connections,
    queryFn: ({ signal }) => loadConnections(signal),
  });
}

export function useSaveConnection() {
  return useMutation({ mutationFn: saveConnection, gcTime: 0 });
}

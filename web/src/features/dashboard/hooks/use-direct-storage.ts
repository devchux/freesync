import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { loadMountStatus, mountStorage, testConnection, type MountStatus } from "../api/direct-storage"
import { inventoryKey } from "./use-inventory"

const mountStatusKey = ["dashboard", "direct", "mount"] as const

export function useMountStatus() {
  return useQuery({
    queryKey: mountStatusKey,
    queryFn: ({ signal }) => loadMountStatus(signal),
    refetchInterval: 2000,
  })
}

export function useTestConnection() {
  return useMutation({ mutationFn: testConnection, gcTime: 0 })
}

export function useMountStorage() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: mountStorage,
    gcTime: 0,
    onSuccess: async (_, { writable }) => {
      await client.cancelQueries({ queryKey: mountStatusKey })
      client.setQueryData<MountStatus>(mountStatusKey, { state: "starting", supported: true, writable })
      void client.invalidateQueries({ queryKey: mountStatusKey })
      void client.invalidateQueries({ queryKey: inventoryKey("direct") })
    },
  })
}

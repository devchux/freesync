import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  loadMountStatus,
  mountStorage,
  loadConnections,
  saveConnection,
  type MountStatus,
} from "../api/storage";

const mountStatusKey = ["dashboard", "direct", "mount"] as const;

export function useMountStatus() {
  return useQuery({
    queryKey: mountStatusKey,
    queryFn: ({ signal }) => loadMountStatus(signal),
    refetchInterval: 2000,
  });
}

export const connectionsKey = ["dashboard", "direct", "connections"] as const;

export function useDirectConnections() {
  return useQuery({
    queryKey: connectionsKey,
    queryFn: ({ signal }) => loadConnections(signal),
  });
}

export function useSaveConnection() {
  return useMutation({ mutationFn: saveConnection, gcTime: 0 });
}

export function useMountStorage() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: mountStorage,
    gcTime: 0,
    onSuccess: async (_, { writable, connectionId }) => {
      await client.cancelQueries({ queryKey: mountStatusKey });
      client.setQueryData<MountStatus>(mountStatusKey, {
        state: "starting",
        supported: true,
        writable,
        connectionId,
      });
      void client.invalidateQueries({ queryKey: mountStatusKey });
    },
  });
}

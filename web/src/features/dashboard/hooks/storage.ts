import { QUERY_KEYS } from "@/utils/constants";
import type { MountStatus } from "../types";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  loadMountStatus,
  mountStorage,
  loadConnections,
  saveConnection,
  stopMount,
} from "../api/storage";

export function useMountStatus() {
  return useQuery({
    queryKey: QUERY_KEYS.mountStatus,
    queryFn: ({ signal }) => loadMountStatus(signal),
    refetchInterval: 2000,
  });
}

export function useDirectConnections() {
  return useQuery({
    queryKey: QUERY_KEYS.connections,
    queryFn: ({ signal }) => loadConnections(signal),
  });
}

export function useSaveConnection() {
  return useMutation({ mutationFn: saveConnection, gcTime: 0 });
}

export function useStopMount() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: stopMount,
    onSuccess: () => client.invalidateQueries({ queryKey: QUERY_KEYS.mountStatus }),
  });
}

export function useMountStorage() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: mountStorage,
    gcTime: 0,
    onSuccess: async (_, { writable, connectionId }) => {
      await client.cancelQueries({ queryKey: QUERY_KEYS.mountStatus });
      client.setQueryData<MountStatus>(QUERY_KEYS.mountStatus, {
        state: "starting",
        supported: true,
        writable,
        connectionId,
      });
      void client.invalidateQueries({ queryKey: QUERY_KEYS.mountStatus });
    },
  });
}

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { QUERY_KEYS } from "@/utils/constants";
import { loadMountStatus, stopMount } from "../api/mount";
import { mountStorage } from "../api/storage";
import type { MountStatus } from "../types";

export function useMountStatus() {
  return useQuery({
    queryKey: QUERY_KEYS.mountStatus,
    queryFn: ({ signal }) => loadMountStatus(signal),
    refetchInterval: 2000,
  });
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

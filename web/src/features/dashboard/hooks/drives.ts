import { useQuery, useQueryClient } from "@tanstack/react-query";
import { loadManagedDrives } from "../api/drives";
import type { ManagedDrivesState } from "../types";

const queryKey = ["dashboard", "managed", "drives"] as const;

export function useManagedDrives() {
  const client = useQueryClient();
  const query = useQuery({
    queryKey,
    queryFn: ({ signal }) => loadManagedDrives(signal),
  });
  const inventory: ManagedDrivesState = query.isPending
    ? { state: "loading" }
    : query.isError
      ? { state: "error" }
      : (query.data ?? { state: "loading" });

  async function markSignedOut() {
    await client.cancelQueries({ queryKey });
    client.setQueryData<ManagedDrivesState>(queryKey, { state: "signed-out" });
  }

  return { inventory, refresh: query.refetch, markSignedOut };
}

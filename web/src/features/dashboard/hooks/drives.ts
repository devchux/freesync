import { QUERY_KEYS } from "@/utils/constants";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { loadManagedDrives } from "../api/drives";
import type { ManagedDrivesState } from "../types";

export function useManagedDrives() {
  const client = useQueryClient();
  const query = useQuery({
    queryKey: QUERY_KEYS.drives,
    queryFn: ({ signal }) => loadManagedDrives(signal),
  });
  const inventory: ManagedDrivesState = query.isPending
    ? { state: "loading" }
    : query.isError
      ? { state: "error" }
      : (query.data ?? { state: "loading" });

  async function markSignedOut() {
    await client.cancelQueries({ queryKey: QUERY_KEYS.drives });
    client.setQueryData<ManagedDrivesState>(QUERY_KEYS.drives, { state: "signed-out" });
  }

  return { inventory, refresh: query.refetch, markSignedOut };
}

import { useQuery } from "@tanstack/react-query";
import { api } from "@/lib/axios";
import { LOCAL_API, QUERY_KEYS } from "@/utils/constants";

type HostStatus = {
  state: string;
  localUrl?: string;
  publicUrl?: string;
  error?: string;
  setup?: { connectionId: string; database: { type: string; address?: string }; port: number; publicUrl: string };
};

export function useHostStatus() {
  return useQuery({
    queryKey: QUERY_KEYS.hostStatus,
    queryFn: async ({ signal }) => (await api.get<HostStatus>(`${LOCAL_API}/host`, { signal })).data,
    refetchInterval: 1500,
  });
}

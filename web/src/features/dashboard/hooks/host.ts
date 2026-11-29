import { useQuery } from "@tanstack/react-query";
import { api } from "@/lib/axios";
import { localAPI } from "../api/local";

type HostStatus = {
  state: string;
  localUrl?: string;
  publicUrl?: string;
  error?: string;
  setup?: { connectionId: string; database: { type: string; address?: string }; port: number; publicUrl: string };
};

export function useHostStatus() {
  return useQuery({
    queryKey: ["local", "host"],
    queryFn: async ({ signal }) => (await api.get<HostStatus>(`${localAPI}/host`, { signal })).data,
    refetchInterval: 1500,
  });
}

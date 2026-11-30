import { api } from "@/lib/axios";
import type { Mode } from "../types";

export async function loadMode(signal: AbortSignal): Promise<Mode> {
  const {
    data: { mode },
  } = await api.get<{ mode: unknown }>("/api/dashboard/mode", { signal });
  if (mode !== "direct" && mode !== "managed")
    throw new Error("Unknown dashboard mode");
  return mode;
}

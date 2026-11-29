import { isAxiosError } from "axios";

export const localAPI = "/api/local";

export function localError(cause: unknown, fallback: string) {
  if (isAxiosError(cause) && typeof cause.response?.data === "string") {
    return cause.response.data.trim() || fallback;
  }
  return fallback;
}

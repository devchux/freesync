import { isAxiosError } from "axios";

export function apiErrorMessage(cause: unknown, fallback: string) {
  if (isAxiosError(cause) && typeof cause.response?.data === "string") {
    return cause.response.data.trim() || fallback;
  }
  return fallback;
}

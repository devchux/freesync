import { useQueryClient } from "@tanstack/react-query";
import { QUERY_KEYS } from "@/utils/constants";
import { DirectStorageSetup } from "./setup";

export function ConnectionForm({ onSaved }: { onSaved?: () => void }) {
  const client = useQueryClient();
  return (
    <DirectStorageSetup
      onSaved={() => {
        void client.invalidateQueries({ queryKey: QUERY_KEYS.connections });
        onSaved?.();
      }}
    />
  );
}

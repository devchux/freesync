import { useQueryClient } from "@tanstack/react-query";
import { connectionsKey } from "../hooks/storage";
import { DirectStorageSetup } from "./setup";

export function ConnectionForm({ onSaved }: { onSaved?: () => void }) {
  const client = useQueryClient();
  return (
    <DirectStorageSetup
      onSaved={() => {
        onSaved?.();
        void client.invalidateQueries({ queryKey: connectionsKey });
      }}
    />
  );
}

import { useQueryClient } from "@tanstack/react-query";
import { connectionsKey } from "../hooks/storage";
import { DirectStorageSetup } from "./setup";

export function ConnectionForm({
  onSaved,
  onCancel,
  hasCancel,
}: {
  onSaved?: () => void;
  onCancel?: () => void;
  hasCancel?: boolean;
}) {
  const client = useQueryClient();
  return (
    <DirectStorageSetup
      hasCancel={hasCancel}
      onCancel={onCancel}
      onSaved={() => {
        onSaved?.();
        void client.invalidateQueries({ queryKey: connectionsKey });
      }}
    />
  );
}

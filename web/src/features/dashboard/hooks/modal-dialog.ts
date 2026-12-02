import { useEffect, useRef } from "react";

export function useModalDialog(key?: string) {
  const dialog = useRef<HTMLDialogElement>(null);

  useEffect(() => {
    const element = dialog.current;
    element?.showModal();
    return () => element?.close();
  }, [key]);

  return dialog;
}

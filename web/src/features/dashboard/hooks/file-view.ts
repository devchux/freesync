import { useSearchParams } from "react-router-dom";
import type { FileView } from "../lib/files";

export function useFileView() {
  const [params, setParams] = useSearchParams();
  const view: FileView = params.get("view") === "list" ? "list" : "grid";
  function setView(next: FileView) {
    const search = new URLSearchParams(params);
    if (next === "list") search.set("view", "list");
    else search.delete("view");
    setParams(search, { replace: true });
  }
  return { view, setView };
}

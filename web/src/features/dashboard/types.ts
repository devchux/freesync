export type Mode = "direct" | "managed"
export type Row = { name: string; access: string; status: string }
export type Inventory =
  | { state: "loading" | "error" | "signed-out" }
  | { state: "ready"; rows: Row[] }

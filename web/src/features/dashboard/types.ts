export type Mode = "direct" | "managed"
export type Row = { name: string; access: string; status: string; owner: boolean; pending: boolean }
export type ManagedDrivesState =
  | { state: "loading" | "error" | "signed-out" }
  | { state: "ready"; rows: Row[] }

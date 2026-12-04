import { MAX_PREVIEW_BYTES } from "@/utils/constants";

export type FileEntry = { name: string; directory: boolean; size: number; created?: string; modified?: string };
export type Selection = { entry: FileEntry; path: string };
export type FileView = "grid" | "list";

const fileNameOrder = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });
const fileSizeNumber = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 });
const previewExtensions = ["jpg", "jpeg", "png", "gif"];

export function formatFileSize(bytes: number) {
  if (bytes < 1024) return `${fileSizeNumber.format(bytes)} B`;
  if (bytes < 1024 ** 2) return `${fileSizeNumber.format(bytes / 1024)} KB`;
  if (bytes < 1024 ** 3) return `${fileSizeNumber.format(bytes / 1024 ** 2)} MB`;
  return `${fileSizeNumber.format(bytes / 1024 ** 3)} GB`;
}

export function sortFileEntries(entries: readonly FileEntry[]) {
  return [...entries].sort(
    (a, b) => Number(b.directory) - Number(a.directory) || fileNameOrder.compare(a.name, b.name),
  );
}

export function fileExtension(name: string) {
  const dot = name.lastIndexOf(".");
  return dot === -1 ? "" : name.slice(dot + 1).toLowerCase();
}

export function canPreviewFile(entry: FileEntry) {
  return !entry.directory && entry.size > 0 && entry.size <= MAX_PREVIEW_BYTES &&
    previewExtensions.includes(fileExtension(entry.name));
}

const imageFormats = ["jpg", "jpeg", "png", "gif", "webp", "avif", "bmp", "ico", "svg", "heic", "heif"];
const videoFormats = ["mp4", "m4v", "webm", "mov", "ogv"];

export function filePreviewType(entry: FileEntry) {
  if (entry.directory) return;
  const extension = fileExtension(entry.name);
  if (imageFormats.includes(extension)) return "image";
  if (videoFormats.includes(extension)) return "video";
  if (extension === "pdf") return "pdf";
  if (extension === "docx") return "word";
  if (["xlsx", "xls", "ods", "csv", "tsv"].includes(extension)) return "sheet";
  if (["txt", "md", "log", "json", "xml", "html", "css", "js", "jsx", "ts", "tsx", "go",
    "py", "rs", "java", "c", "cpp", "h", "sh", "sql", "yaml", "yml", "toml"].includes(extension)) return "text";
}

export function folderSearch(path: string, view: FileView) {
  const search = new URLSearchParams();
  if (path) search.set("folder", path);
  if (view === "list") search.set("view", "list");
  return { search: search.toString() };
}

export function itemKind(entry: FileEntry) {
  const extension = fileExtension(entry.name);
  return entry.directory ? "Folder" : extension ? `${extension.toUpperCase()} file` : "File";
}

import { DIRECT_API, PREVIEW_CACHE_MS, QUERY_KEYS } from "@/utils/constants";
import { canPreviewFile, fileExtension, type FileEntry } from "@/features/dashboard/lib/files";
import {
  Archive,
  AudioLines,
  Braces,
  File,
  FileImage,
  FileSpreadsheet,
  FileText,
  Presentation,
  Video,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import folderImage from "@/assets/folder.png";
import { api } from "@/lib/axios";
import type { SavedConnection } from "../types";

const fileTypes = [
  {
    extensions: [
      "jpg",
      "jpeg",
      "png",
      "webp",
      "gif",
      "svg",
      "heic",
      "avif",
      "bmp",
      "tif",
      "tiff",
    ],
    icon: FileImage,
    color: "text-violet-600",
  },
  {
    extensions: ["xlsx", "xls", "csv", "tsv", "ods"],
    icon: FileSpreadsheet,
    color: "text-emerald-700",
  },
  {
    extensions: ["ppt", "pptx", "odp", "key"],
    icon: Presentation,
    color: "text-amber-700",
  },
  { extensions: ["pdf"], icon: FileText, color: "text-rose-600" },
  {
    extensions: ["doc", "docx", "odt", "txt", "rtf", "md"],
    icon: FileText,
    color: "text-blue-700",
  },
  {
    extensions: ["zip", "rar", "7z", "gz", "tar"],
    icon: Archive,
    color: "text-amber-700",
  },
  {
    extensions: ["mp4", "mov", "avi", "mkv", "webm"],
    icon: Video,
    color: "text-violet-600",
  },
  {
    extensions: ["mp3", "wav", "aac", "ogg", "flac"],
    icon: AudioLines,
    color: "text-pink-600",
  },
  {
    extensions: [
      "js",
      "ts",
      "tsx",
      "go",
      "py",
      "json",
      "html",
      "css",
      "xml",
      "yaml",
      "yml",
    ],
    icon: Braces,
    color: "text-sky-700",
  },
];

export function FileVisual({
  entry,
  compact = false,
}: {
  entry: FileEntry;
  compact?: boolean;
}) {
  const type = fileTypes.find(({ extensions }) =>
    extensions.includes(fileExtension(entry.name)),
  );
  const size = compact ? "size-5" : "size-14 sm:size-16";
  if (entry.directory) {
    return <img src={folderImage} alt="" className={`${size} shrink-0 object-contain`} />;
  }
  const Icon = type?.icon ?? File;
  const color = type?.color ?? "text-muted-foreground";
  return (
    <Icon
      aria-hidden="true"
      strokeWidth={1.45}
      className={`${size} ${color}`}
    />
  );
}

export function FileThumbnail({
  entry,
  connection,
  path,
  passphrase,
}: {
  entry: FileEntry;
  connection: SavedConnection;
  path: string;
  passphrase?: string;
}) {
  const frame = useRef<HTMLDivElement>(null);
  const [visible, setVisible] = useState(false);
  const eligible = canPreviewFile(entry);

  useEffect(() => {
    if (!eligible || !frame.current) return;
    if (!("IntersectionObserver" in window)) {
      setVisible(true);
      return;
    }
    const observer = new IntersectionObserver(
      ([intersection]) => {
        if (!intersection.isIntersecting) return;
        setVisible(true);
        observer.disconnect();
      },
      { rootMargin: "160px" },
    );
    observer.observe(frame.current);
    return () => observer.disconnect();
  }, [eligible]);

  const preview = useQuery({
    queryKey: [...QUERY_KEYS.filePreview, connection.id, path, entry.size],
    queryFn: async ({ signal }) => {
      const { data } = await api.post<Blob>(
        `${DIRECT_API}/files/preview`,
        {
          connectionId: connection.id,
          path,
          passphrase: passphrase ?? "",
        },
        { signal, responseType: "blob" },
      );
      return data;
    },
    enabled: eligible && visible,
    retry: false,
    staleTime: PREVIEW_CACHE_MS,
    gcTime: PREVIEW_CACHE_MS,
  });

  const [url, setUrl] = useState("");
  useEffect(() => {
    if (!preview.data) {
      setUrl("");
      return;
    }
    const objectUrl = URL.createObjectURL(preview.data);
    setUrl(objectUrl);
    return () => URL.revokeObjectURL(objectUrl);
  }, [preview.data]);

  return (
    <div
      ref={frame}
      className="grid h-20 w-full place-items-center overflow-hidden rounded-md sm:h-24"
    >
      {url ? (
        <img
          alt=""
          src={url}
          className="h-full max-h-24 w-full object-contain"
        />
      ) : (
        <FileVisual entry={entry} />
      )}
    </div>
  );
}

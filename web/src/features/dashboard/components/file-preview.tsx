import { Download, File, X } from "lucide-react";
import { lazy, Suspense, useEffect, useId, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { apiErrorMessage } from "@/utils/errors";
import { createFileTransfer } from "../api/files";
import { fileExtension, filePreviewType, formatFileSize, type Selection } from "../lib/files";
import { useModalDialog } from "../hooks/modal-dialog";

const PDFPreview = lazy(() => import("./pdf-preview"));
const DocumentPreview = lazy(() => import("./document-preview"));

export function FilePreview({ target, connectionId, passphrase, previewURL, downloadURL, onClose }: {
  target: Selection;
  connectionId?: string;
  passphrase?: string;
  previewURL?: string;
  downloadURL?: string;
  onClose: () => void;
}) {
  const dialog = useModalDialog();
  const title = useId();
  const [source, setSource] = useState("");
  const [error, setError] = useState("");
  const [downloadError, setDownloadError] = useState("");
  const [downloading, setDownloading] = useState(false);
  const downloadRequest = useRef<AbortController | null>(null);
  const { entry, path } = target;
  const format = filePreviewType(entry);
  const limit = format === "text" ? 2 * 1024 ** 2 : 32 * 1024 ** 2;
  const oversized = ["word", "sheet", "text"].some((type) => format === type) && entry.size > limit;

  useEffect(() => {
    if (!format || oversized) return;
    const request = new AbortController();
    const open = connectionId
      ? createFileTransfer({ entry, path }, connectionId, passphrase, true, request.signal).then(({ data }) => data.url)
      : Promise.resolve(previewURL ?? "");
    open.then((url) => { if (!request.signal.aborted) setSource(url); }).catch((cause) => {
      if (!request.signal.aborted) setError(apiErrorMessage(cause, "Couldn’t open the preview."));
    });
    return () => request.abort();
  }, [connectionId, entry, path, passphrase, previewURL, format, oversized]);

  useEffect(() => () => downloadRequest.current?.abort(), []);

  async function download() {
    if (!connectionId || downloadRequest.current) return;
    const request = new AbortController();
    downloadRequest.current = request;
    setDownloading(true);
    setDownloadError("");
    try {
      const { data } = await createFileTransfer(target, connectionId, passphrase, false, request.signal);
      if (request.signal.aborted) return;
      const link = document.createElement("a");
      link.href = data.url;
      link.download = entry.name;
      dialog.current?.append(link);
      link.click();
      link.remove();
    } catch (cause) {
      if (!request.signal.aborted) setDownloadError(apiErrorMessage(cause, "Couldn’t download the file."));
    } finally {
      downloadRequest.current = null;
      if (!request.signal.aborted) setDownloading(false);
    }
  }

  const unavailable = error || (oversized ? "This file is too large to preview." : !format ? "Preview unavailable for this file type." : "");
  return (
    <dialog ref={dialog} aria-labelledby={title} onClose={() => { if (!dialog.current?.open) onClose(); }}
      className="fixed inset-0 m-auto h-[100dvh] max-h-none w-full max-w-none overflow-hidden bg-card text-card-foreground shadow-xl backdrop:bg-black/60 sm:h-[calc(100dvh-3rem)] sm:w-[calc(100%-3rem)] sm:rounded-xl sm:border">
      <div className="grid h-full grid-rows-[auto_minmax(0,1fr)]">
        <header className="flex items-center gap-2 border-b px-3 py-2 sm:gap-4 sm:px-5">
          <File className="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
          <div className="min-w-0 flex-1">
            <h2 id={title} className="truncate font-medium" title={entry.name}>{entry.name}</h2>
            <p className="text-xs text-muted-foreground">{formatFileSize(entry.size)}</p>
          </div>
          {connectionId && <Button variant="ghost" onClick={() => void download()} disabled={downloading}>
            <Download aria-hidden="true" /> {downloading ? "Preparing…" : "Download"}
          </Button>}
          {downloadURL && <Button variant="ghost" render={<a href={downloadURL} download />} nativeButton={false}>
            <Download aria-hidden="true" /> Download
          </Button>}
          <Button variant="ghost" size="icon" aria-label="Close preview" onClick={() => dialog.current?.close()}>
            <X aria-hidden="true" />
          </Button>
        </header>
        <div className="relative min-h-0 overflow-auto bg-muted/50">
          {downloadError && <p role="alert" className="absolute inset-x-0 top-0 z-10 bg-card p-3 text-center text-destructive">{downloadError}</p>}
          {unavailable ? <PreviewStatus>{unavailable}</PreviewStatus>
            : !source ? <PreviewStatus loading>Opening preview…</PreviewStatus>
            : <Suspense fallback={<PreviewStatus loading>Opening preview…</PreviewStatus>}>
                {format === "image" && <ImagePreview url={source} name={entry.name} onError={setError} />}
                {format === "video" && <div className="grid h-full place-items-center p-4">
                  <video src={source} controls playsInline preload="metadata" aria-label={entry.name}
                    className="max-h-full max-w-full" onError={() => setError("This video format or codec couldn’t play in your browser.")} />
                </div>}
                {format === "pdf" && <PDFPreview url={source} onError={setError} />}
                {(format === "word" || format === "sheet" || format === "text") &&
                  <DocumentPreview url={source} format={format} name={entry.name} limit={limit} onError={setError} />}
              </Suspense>}
        </div>
      </div>
    </dialog>
  );
}

export function PreviewStatus({ children, loading }: { children: string; loading?: boolean }) {
  return <div className="grid h-full place-content-center gap-3 p-6 text-center text-sm text-muted-foreground" role={loading ? "status" : undefined}>
    <File className="mx-auto size-8" aria-hidden="true" />
    {children}
  </div>;
}

function ImagePreview({ url, name, onError }: { url: string; name: string; onError: (message: string) => void }) {
  const [converted, setConverted] = useState("");
  const [converting, setConverting] = useState(false);
  const [zoom, setZoom] = useState(false);

  useEffect(() => {
    if (!converting) return;
    const request = new AbortController();
    let objectURL = "";
    async function convert() {
      const blob = await readPreview(url, 32 * 1024 ** 2, request.signal);
      const { heicTo } = await import("heic-to/csp");
      if (request.signal.aborted) return;
      const jpeg = await heicTo({ blob, type: "image/jpeg", quality: 0.9 });
      if (request.signal.aborted) return;
      objectURL = URL.createObjectURL(jpeg);
      setConverted(objectURL);
    }
    void convert().catch(() => { if (!request.signal.aborted) onError("This HEIC image couldn’t be converted for preview."); });
    return () => {
      request.abort();
      if (objectURL) URL.revokeObjectURL(objectURL);
    };
  }, [converting, url, onError]);

  if (converting && !converted) return <PreviewStatus loading>Decoding HEIC image…</PreviewStatus>;
  return <div className="relative h-full overflow-auto">
    <Button variant="outline" size="sm" className="sticky left-3 top-3 z-10" onClick={() => setZoom(!zoom)}>
      {zoom ? "Fit image" : "Actual size"}
    </Button>
    <div className="grid min-h-[calc(100%-3rem)] min-w-full w-max place-items-center px-4 pb-4">
      <img src={converted || url} alt={name} className={zoom ? "max-w-none" : "max-h-[75dvh] max-w-[calc(100vw-6rem)] object-contain"}
        onError={() => {
          if (!converting && ["heic", "heif"].includes(fileExtension(name))) setConverting(true);
          else onError("This image couldn’t be displayed.");
        }} />
    </div>
  </div>;
}

export async function readPreview(url: string, limit: number, signal: AbortSignal) {
  const response = await fetch(url, { signal });
  if (!response.ok || !response.body) throw new Error("Couldn’t read the file.");
  const reader = response.body.getReader();
  const chunks: BlobPart[] = [];
  let size = 0;
  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) return new Blob(chunks);
      size += value.byteLength;
      if (size > limit) throw new Error("This file is too large to preview.");
      chunks.push(value.slice());
    }
  } finally {
    await reader.cancel().catch(() => undefined);
    reader.releaseLock();
  }
}

import { useEffect, useRef, useState } from "react";
import { Document, Page, pdfjs } from "react-pdf";
import workerURL from "pdfjs-dist/build/pdf.worker.min.mjs?url";
import "react-pdf/dist/Page/TextLayer.css";
import { Button } from "@/components/ui/button";
import { PreviewStatus } from "./file-preview";

pdfjs.GlobalWorkerOptions.workerSrc = workerURL;

export default function PDFPreview({ url, onError }: { url: string; onError: (message: string) => void }) {
  const [pages, setPages] = useState(0);
  const [page, setPage] = useState(1);
  const [zoom, setZoom] = useState(1);
  const [width, setWidth] = useState(720);
  const pane = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const element = pane.current;
    if (!element) return;
    const observer = new ResizeObserver(([entry]) => setWidth(Math.max(1, Math.min(850, entry.contentRect.width - 24))));
    observer.observe(element);
    return () => observer.disconnect();
  }, []);

  return <div className="grid h-full grid-rows-[auto_minmax(0,1fr)]">
    <div className="flex flex-wrap items-center justify-center gap-2 border-b bg-card p-2">
      <Button size="sm" variant="ghost" disabled={page <= 1} onClick={() => setPage(page - 1)}>Previous</Button>
      <span aria-live="polite" className="text-sm tabular-nums">{pages ? `${page} / ${pages}` : "PDF"}</span>
      <Button size="sm" variant="ghost" disabled={page >= pages} onClick={() => setPage(page + 1)}>Next</Button>
      <Button size="sm" variant="outline" aria-label="Zoom out" disabled={zoom <= 0.5} onClick={() => setZoom(zoom - 0.25)}>−</Button>
      <Button size="sm" variant="outline" aria-label="Fit page width" onClick={() => setZoom(1)}>{zoom * 100}%</Button>
      <Button size="sm" variant="outline" aria-label="Zoom in" disabled={zoom >= 2} onClick={() => setZoom(zoom + 0.25)}>+</Button>
    </div>
    <div ref={pane} className="overflow-auto">
      <Document className="mx-auto w-max min-w-full p-3" file={url}
        loading={<PreviewStatus loading>Loading PDF…</PreviewStatus>}
        onLoadSuccess={({ numPages }) => setPages(numPages)}
        onLoadError={() => onError("This PDF couldn’t be opened.")}>
        <Page className="mx-auto shadow-sm" pageNumber={page} width={width} scale={zoom}
          renderAnnotationLayer={false} onRenderError={() => onError("This PDF page couldn’t be displayed.")} />
      </Document>
    </div>
  </div>;
}

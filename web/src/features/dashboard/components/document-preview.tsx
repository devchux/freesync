import { useEffect, useState } from "react";
import type { WorkBook } from "xlsx";
import { PreviewStatus, readPreview } from "./file-preview";

type Content = { kind: "text" | "word"; text: string } | { kind: "sheet"; book: WorkBook };

export default function DocumentPreview({ url, format, name, limit, onError }: {
  url: string;
  format: "text" | "word" | "sheet";
  name: string;
  limit: number;
  onError: (message: string) => void;
}) {
  const [content, setContent] = useState<Content>();
  const [sheet, setSheet] = useState(0);

  useEffect(() => {
    const request = new AbortController();
    async function load() {
      const blob = await readPreview(url, limit, request.signal);
      if (format === "text") {
        return { kind: "text", text: await blob.text() } as const;
      }
      if (format === "sheet") {
        const { read } = await import("xlsx");
        const book = read(await blob.arrayBuffer(), { sheetRows: 501 });
        return { kind: "sheet", book } as const;
      }
      const { renderAsync } = await import("docx-preview");
      const isolated = document.implementation.createHTMLDocument("");
      const container = isolated.createElement("div");
      await renderAsync(blob, container, undefined, {
        renderAltChunks: false,
        renderComments: false,
        useBase64URL: true,
        ignoreFonts: true,
      });
      const policy = "default-src 'none'; img-src data:; style-src 'unsafe-inline';";
      const text = `<!doctype html><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="${policy}"><style>body{margin:0;background:#e9e9e9}</style>${container.innerHTML}`;
      return { kind: "word", text } as const;
    }
    void load().then((result) => { if (!request.signal.aborted) setContent(result); })
      .catch(() => { if (!request.signal.aborted) onError("This file couldn’t be rendered in the preview."); });
    return () => request.abort();
  }, [url, format, limit, onError]);

  if (!content) return <PreviewStatus loading>Rendering preview…</PreviewStatus>;
  if (content.kind === "word") return <iframe title={name} sandbox="" srcDoc={content.text} className="block h-full w-full" />;
  if (content.kind === "text") return <pre className="min-w-max p-4 text-sm leading-6">
    {content.text.split(/\r\n|\n|\r/, 10_001).map((line, index) => index === 10_000
      ? <div key={index}>Download the file to view the remaining lines.</div>
      : <div key={index}><span className="mr-4 inline-block w-12 select-none text-right text-muted-foreground" aria-hidden="true">{index + 1}</span>{line}</div>)}
  </pre>;
  if (content.kind === "sheet") {
    const names = content.book.SheetNames;
    const active = content.book.Sheets[names[sheet]];
    const range = active?.["!ref"]?.split(":").at(-1) ?? "";
    const match = /^([A-Z]+)(\d+)$/.exec(range);
    const columnCount = match ? [...match[1]].reduce((count, letter) => count * 26 + letter.charCodeAt(0) - 64, 0) : 0;
    const rowCount = match ? Number(match[2]) : 0;
    const columns = Array.from({ length: Math.min(columnCount, 50) }, (_, index) =>
      index < 26 ? String.fromCharCode(65 + index) : `A${String.fromCharCode(65 + index - 26)}`);
    return <div className="grid h-full grid-rows-[auto_minmax(0,1fr)]">
      <div className="flex items-center gap-2 overflow-x-auto border-b bg-card p-2" aria-label="Worksheets">
        {names.map((label, index) => <button key={label} type="button" aria-pressed={sheet === index}
          className="shrink-0 rounded-md px-3 py-1.5 text-sm hover:bg-muted aria-pressed:bg-muted aria-pressed:font-semibold"
          onClick={() => setSheet(index)}>{label}</button>)}
      </div>
      <div className="overflow-auto">
        {rowCount ? <table className="min-w-full border-collapse bg-card text-sm" aria-label={names[sheet]}>
          <thead className="sticky top-0 bg-muted"><tr><td />
            {columns.map((column) => <th scope="col" key={column} className="border px-3 py-1 font-medium">{column}</th>)}
          </tr></thead>
          <tbody>
            {Array.from({ length: Math.min(rowCount, 500) }, (_, index) => {
              const row = index + 1;
              return <tr key={row}><th scope="row" className="border bg-muted px-3 py-1 font-medium">{row}</th>
                {columns.map((column) => <td key={column} className="min-w-20 whitespace-nowrap border px-3 py-1">
                  {String(active[`${column}${row}`]?.w ?? active[`${column}${row}`]?.v ?? "")}
                </td>)}
              </tr>;
            })}
          </tbody>
        </table> : <PreviewStatus>This worksheet is empty.</PreviewStatus>}
        {(rowCount > 500 || columnCount > 50) && <p className="p-3 text-sm text-muted-foreground">Showing up to 500 rows and 50 columns. Download to view the full sheet.</p>}
      </div>
    </div>;
  }
}

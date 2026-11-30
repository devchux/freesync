import type { ReactNode } from "react"
import { AlertCircle, Database } from "lucide-react"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty"
import { Skeleton } from "@/components/ui/skeleton"

export function StatusMessage({ title, children, error = false, loading = false }: {
  title: string
  children?: ReactNode
  error?: boolean
  loading?: boolean
}) {
  if (error) {
    return (
      <Alert variant="destructive">
        <AlertCircle aria-hidden="true" />
        <AlertTitle>{title}</AlertTitle>
        {children && <AlertDescription>{children}</AlertDescription>}
      </Alert>
    )
  }

  return (
    <Empty role="status">
      <EmptyHeader>
        <EmptyMedia variant="icon">
          {loading ? <Skeleton aria-hidden="true" className="size-5" /> : <Database aria-hidden="true" />}
        </EmptyMedia>
        <EmptyTitle>{title}</EmptyTitle>
        {children && <EmptyDescription>{children}</EmptyDescription>}
      </EmptyHeader>
    </Empty>
  )
}

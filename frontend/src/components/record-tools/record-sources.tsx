import { FileText } from "lucide-react"
import Link from "next/link"

import { formatDate } from "@/lib/format"
import { profilePath } from "@/lib/navigation"
import type { RecordSource } from "@/lib/types"

export function RecordSourceLink({ profileId, source }: { profileId: string; source: RecordSource }) {
  return (
    <Link
      href={profilePath(profileId, `documents/${source.document_id}`)}
      className="inline-flex max-w-full items-start gap-1.5 rounded text-xs font-medium text-primary underline-offset-4 hover:underline"
    >
      <FileText className="mt-0.5 size-3.5 shrink-0" aria-hidden />
      <span className="min-w-0 wrap-break-word">{source.title} · {formatDate(source.date)}</span>
    </Link>
  )
}

export function RecordSources({ profileId, sources }: { profileId: string; sources: RecordSource[] }) {
  return (
    <ul className="space-y-2">
      {sources.map((source) => (
        <li key={`${source.document_id}-${source.quote ?? ""}`} className="space-y-0.5">
          <RecordSourceLink profileId={profileId} source={source} />
          {source.quote ? (
            <blockquote className="border-l-2 pl-2 text-sm text-muted-foreground wrap-break-word">
              {source.quote}
            </blockquote>
          ) : null}
        </li>
      ))}
    </ul>
  )
}

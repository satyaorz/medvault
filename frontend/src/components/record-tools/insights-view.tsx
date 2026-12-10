"use client"

import { Activity, AlertTriangle } from "lucide-react"
import Link from "next/link"

import { ErrorState } from "@/components/common/error-state"
import { PageHeader } from "@/components/common/page-header"
import { RecordSources } from "@/components/record-tools/record-sources"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { useRecordInsights } from "@/hooks/use-record-tools"
import { formatDate } from "@/lib/format"
import { profilePath } from "@/lib/navigation"
import type { RecordInsight, RecordInsightKind } from "@/lib/types"

const labels: Record<RecordInsightKind, string> = {
  allergy_conflict: "Allergy conflict",
  diagnosis_new: "New diagnosis",
  lab_movement: "Lab movement",
  medication_new: "Newly recorded medicine",
  medication_changed: "Prescription changed",
  medication_returned: "Medicine listed again",
  medication_omitted: "Missing from later list",
  medication_stop_reported: "Documented stop",
}

function InsightList({ items, profileId }: { items: RecordInsight[]; profileId: string }) {
  return (
    <ul className="grid gap-3 sm:grid-cols-2">
      {items.map((item) => (
        <li key={`${item.kind}-${item.label}-${item.detail}-${item.sources.map((s) => s.document_id).join("-")}`}>
          <Card className="h-full py-4">
            <CardContent className="space-y-3 px-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <Badge variant={item.kind === "allergy_conflict" ? "destructive" : "outline"}>{labels[item.kind]}</Badge>
                <span className="text-xs text-muted-foreground">{formatDate(item.date)}</span>
              </div>
              <div>
                <h3 className="font-medium wrap-break-word">{item.label}</h3>
                <p className="text-sm text-muted-foreground wrap-break-word">{item.detail}</p>
              </div>
              <RecordSources profileId={profileId} sources={item.sources} />
            </CardContent>
          </Card>
        </li>
      ))}
    </ul>
  )
}

export function InsightsView({ profileId }: { profileId: string }) {
  const insights = useRecordInsights(profileId)

  return (
    <div className="space-y-6">
      <PageHeader title="Record changes" description="Compare prescriptions, lab results and diagnoses across your documents." />
      {insights.isError ? <ErrorState error={insights.error} onRetry={() => insights.refetch()} /> : null}
      {insights.isPending ? <p role="status" className="text-sm text-muted-foreground">Checking processed documents…</p> : null}
      {insights.data ? (
        <>
          <section className="space-y-3">
            <h2 className="flex items-center gap-2 font-semibold"><AlertTriangle className="size-4 text-warning" aria-hidden /> Conflicts to check</h2>
            {insights.data.conflicts.length ? (
              <InsightList profileId={profileId} items={insights.data.conflicts} />
            ) : <p className="text-sm text-muted-foreground">No conflicting allergy declarations found.</p>}
          </section>
          <section className="space-y-3">
            <h2 className="flex items-center gap-2 font-semibold"><Activity className="size-4 text-primary" aria-hidden /> Changes in your record</h2>
            {insights.data.changes.length ? (
              <InsightList profileId={profileId} items={insights.data.changes} />
            ) : <p className="text-sm text-muted-foreground">Changes appear here as records are processed and reviewed.</p>}
          </section>
        </>
      ) : null}
    </div>
  )
}

export function ConflictNotice({ profileId }: { profileId: string }) {
  const count = useRecordInsights(profileId).data?.conflicts.length ?? 0
  if (!count) return null

  return (
    <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-warning/30 bg-warning/10 p-4">
      <p className="flex items-center gap-2 text-sm font-medium">
        <AlertTriangle className="size-4 text-warning" aria-hidden />
        {count === 1 ? "1 allergy conflict to check" : `${count} allergy conflicts to check`}
      </p>
      <Button asChild variant="outline" size="sm">
        <Link href={profilePath(profileId, "insights")}>Compare documents</Link>
      </Button>
    </div>
  )
}

import { RecordSourceLink } from "@/components/record-tools/record-sources"
import { formatDate } from "@/lib/format"
import type { DoctorSummary } from "@/lib/types"

export function DoctorSummarySheet({ summary, profileId }: { summary: DoctorSummary; profileId?: string }) {
  return (
    <article className="doctor-summary-sheet space-y-5 rounded-xl border bg-card p-5 sm:p-7">
      <header className="space-y-1 border-b pb-4">
        <p className="text-sm font-medium text-muted-foreground">Doctor summary</p>
        <h2 className="text-2xl font-semibold tracking-tight wrap-break-word">{summary.name}</h2>
        <p className="text-sm text-muted-foreground">
          {summary.date_of_birth ? `Born ${formatDate(summary.date_of_birth)} · ` : ""}Record as of {formatDate(summary.as_of)}
        </p>
      </header>
      <div className="doctor-summary-sections grid gap-x-8 gap-y-5 sm:grid-cols-2">
        {summary.sections.map((section) => (
          <section key={section.title} className="min-w-0 space-y-2">
            <h3 className="text-sm font-semibold">{section.title}</h3>
            {section.facts.length > 0 ? (
              <ul className="space-y-1.5">
                {section.facts.map((fact, index) => (
                  <li key={`${fact.label}-${fact.date ?? ""}-${index}`} className="text-sm wrap-break-word">
                    <span className="font-medium">{fact.label}</span>
                    {fact.detail ? <span> · {fact.detail}</span> : null}
                    {fact.date ? <span className="text-muted-foreground"> · {formatDate(fact.date)}</span> : null}
                    {profileId && fact.source ? (
                      <div className="print:hidden"><RecordSourceLink profileId={profileId} source={fact.source} /></div>
                    ) : null}
                  </li>
                ))}
              </ul>
            ) : <p className="text-sm text-muted-foreground">None recorded</p>}
            {section.total > section.facts.length ? (
              <p className="text-xs text-muted-foreground">{section.total - section.facts.length} more in the full record</p>
            ) : null}
          </section>
        ))}
      </div>
    </article>
  )
}

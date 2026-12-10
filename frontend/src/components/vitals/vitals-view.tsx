"use client"

import { useQuery } from "@tanstack/react-query"
import { HeartPulse } from "lucide-react"

import { ErrorState } from "@/components/common/error-state"
import { PageHeader } from "@/components/common/page-header"
import { RecordSourceLink } from "@/components/record-tools/record-sources"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { api } from "@/lib/api"
import { VITAL_CODES } from "@/lib/constants"
import { formatDate } from "@/lib/format"
import { formatVital } from "@/lib/items"
import { qk } from "@/lib/query-keys"

export function VitalsView({ profileId }: { profileId: string }) {
  const readings = useQuery({ queryKey: qk.vitals(profileId), queryFn: () => api.vitals(profileId), staleTime: 0 })
  const latest = VITAL_CODES.flatMap((code) => {
    const reading = readings.data?.find((r) => r.code === code)
    return reading ? [reading] : []
  })

  return (
    <div className="space-y-5">
      <PageHeader title="Vitals" description="Blood pressure, pulse, and weight recorded in your documents." />
      {readings.isPending ? <p role="status" className="text-sm text-muted-foreground">Loading readings…</p> : null}
      {readings.isError ? <ErrorState error={readings.error} onRetry={() => readings.refetch()} /> : null}
      {readings.data?.length === 0 ? (
        <Card>
          <CardContent className="flex items-center gap-3 text-sm text-muted-foreground">
            <HeartPulse className="size-5 shrink-0" aria-hidden />
            Readings will appear here once a document has been processed and any uncertain values have been reviewed.
          </CardContent>
        </Card>
      ) : null}
      {latest.length > 0 ? (
        <div className="grid gap-3 sm:grid-cols-3">
          {latest.map((reading) => (
            <Card key={reading.code} className="gap-2">
              <CardHeader><CardTitle>{reading.label}</CardTitle></CardHeader>
              <CardContent className="space-y-1">
                <p className="text-xl font-semibold tabular-nums">{formatVital(reading)}</p>
                <p className="text-sm text-muted-foreground">{formatDate(reading.measured_at, "Undated")}</p>
              </CardContent>
            </Card>
          ))}
        </div>
      ) : null}
      {readings.data?.length ? (
        <section className="space-y-3">
          <h2 className="font-semibold">Reading history</h2>
          <div className="rounded-lg border bg-card">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Measured on</TableHead><TableHead>Vital sign</TableHead>
                  <TableHead>Reading</TableHead><TableHead>Source</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {readings.data.map((reading) => (
                  <TableRow key={reading.id}>
                    <TableCell>{formatDate(reading.measured_at, "Undated")}</TableCell>
                    <TableCell>{reading.label}</TableCell>
                    <TableCell className="font-medium tabular-nums">{formatVital(reading)}</TableCell>
                    <TableCell><RecordSourceLink profileId={profileId} source={reading.source} /></TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        </section>
      ) : null}
    </div>
  )
}

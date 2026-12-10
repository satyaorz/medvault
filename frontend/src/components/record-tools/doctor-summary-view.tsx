"use client"

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Copy, Link2, Printer } from "lucide-react"
import { useState } from "react"
import { toast } from "sonner"

import { ErrorState } from "@/components/common/error-state"
import { PageHeader } from "@/components/common/page-header"
import { DoctorSummarySheet } from "@/components/record-tools/doctor-summary-sheet"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { api } from "@/lib/api"
import { formatDateTime } from "@/lib/format"
import { qk } from "@/lib/query-keys"

function SummarySharing({ profileId }: { profileId: string }) {
  const [hours, setHours] = useState("24")
  const [link, setLink] = useState<{ id: string; url: string } | null>(null)
  const queryClient = useQueryClient()
  const shares = useQuery({ queryKey: qk.summaryShares(profileId), queryFn: () => api.summaryShares.list(profileId) })
  const create = useMutation({
    mutationFn: () => api.summaryShares.create(profileId, Number(hours)),
    onSuccess: (share) => {
      const url = new URL("/shared-summary", window.location.origin)
      url.hash = share.token
      setLink({ id: share.id, url: url.toString() })
      return queryClient.invalidateQueries({ queryKey: qk.summaryShares(profileId) })
    },
  })
  const revoke = useMutation({
    mutationFn: (id: string) => api.summaryShares.revoke(profileId, id),
    onSuccess: (_data, id) => {
      setLink((current) => current?.id === id ? null : current)
      toast.success("Link revoked")
      return queryClient.invalidateQueries({ queryKey: qk.summaryShares(profileId) })
    },
  })

  async function copyLink() {
    if (!link) return
    try {
      await navigator.clipboard.writeText(link.url)
      toast.success("Link copied")
    } catch {
      toast.error("Select and copy the link from the field.")
    }
  }

  return (
    <Card className="print:hidden">
      <CardHeader><CardTitle>Share with a clinician</CardTitle></CardHeader>
      <CardContent className="space-y-4">
        <p className="text-sm text-muted-foreground">
          Anyone with the link can open this profile’s latest summary until it expires or you revoke access.
        </p>
        <div className="flex flex-wrap items-end gap-3">
          <div className="space-y-1.5">
            <Label htmlFor="share-expiry">Link expires after</Label>
            <Select value={hours} onValueChange={setHours}>
              <SelectTrigger id="share-expiry"><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem value="1">1 hour</SelectItem>
                <SelectItem value="24">24 hours</SelectItem>
                <SelectItem value="168">7 days</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <Button type="button" onClick={() => create.mutate()} disabled={create.isPending}>
            <Link2 aria-hidden /> {create.isPending ? "Creating…" : "Create link"}
          </Button>
        </div>
        {create.isError ? <ErrorState error={create.error} title="Couldn’t create a link" /> : null}
        {link ? (
          <div className="space-y-1.5">
            <Label htmlFor="summary-link">Share link</Label>
            <div className="flex flex-wrap gap-2">
              <Input id="summary-link" readOnly value={link.url} onFocus={(event) => event.target.select()} className="min-w-0 flex-1" />
              <Button type="button" variant="outline" onClick={copyLink}><Copy aria-hidden /> Copy link</Button>
            </div>
          </div>
        ) : null}
        {shares.isError ? <ErrorState error={shares.error} onRetry={() => shares.refetch()} /> : null}
        {revoke.isError ? <ErrorState error={revoke.error} title="Couldn’t revoke the link" /> : null}
        {shares.data?.length ? (
          <section className="space-y-2 border-t pt-3">
            <h2 className="text-sm font-medium">Active links</h2>
            <ul className="divide-y">
              {shares.data.map((share) => (
                <li key={share.id} className="flex flex-wrap items-center justify-between gap-2 py-2 text-sm">
                  <div>
                    <p>Expires {formatDateTime(share.expires_at)}</p>
                    <p className="text-xs text-muted-foreground">Created {formatDateTime(share.created_at)}</p>
                  </div>
                  <Button type="button" variant="destructive" size="sm" disabled={revoke.isPending} onClick={() => revoke.mutate(share.id)}>
                    Revoke access
                  </Button>
                </li>
              ))}
            </ul>
          </section>
        ) : null}
      </CardContent>
    </Card>
  )
}

export function DoctorSummaryView({ profileId }: { profileId: string }) {
  const summary = useQuery({
    queryKey: qk.doctorSummary(profileId),
    queryFn: () => api.doctorSummary(profileId),
    staleTime: 0,
  })
  return (
    <div className="max-w-4xl space-y-5">
      <PageHeader title="Doctor summary" className="print:hidden"
        actions={<Button type="button" variant="outline" disabled={!summary.data} onClick={() => window.print()}><Printer aria-hidden /> Print</Button>} />
      {summary.isPending ? <p role="status" className="text-sm text-muted-foreground">Preparing the summary…</p> : null}
      {summary.isError ? <ErrorState error={summary.error} onRetry={() => summary.refetch()} /> : null}
      {summary.data ? <DoctorSummarySheet summary={summary.data} profileId={profileId} /> : null}
      {summary.data ? <SummarySharing profileId={profileId} /> : null}
    </div>
  )
}

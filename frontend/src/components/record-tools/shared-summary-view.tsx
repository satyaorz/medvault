"use client"

import { useQuery } from "@tanstack/react-query"
import { Printer } from "lucide-react"
import { useSyncExternalStore } from "react"

import { ErrorState } from "@/components/common/error-state"
import { Logo } from "@/components/layout/logo"
import { DoctorSummarySheet } from "@/components/record-tools/doctor-summary-sheet"
import { Button } from "@/components/ui/button"
import { ApiError, api } from "@/lib/api"

function subscribeToFragment(listener: () => void) {
  window.addEventListener("hashchange", listener)
  return () => window.removeEventListener("hashchange", listener)
}

export function SharedSummaryView() {
  const token = useSyncExternalStore(subscribeToFragment, () => window.location.hash.slice(1), () => null)
  const valid = token !== null && /^[A-Za-z0-9_-]{43}$/.test(token)
  const summary = useQuery({
    queryKey: ["shared-summary", token],
    queryFn: ({ signal }) => api.summaryShares.open(token!, signal),
    enabled: valid,
    gcTime: 0,
    staleTime: 0,
  })
  const unavailable = token !== null && (!valid || (summary.error instanceof ApiError && summary.error.status === 404))

  return (
    <main className="mx-auto w-full max-w-3xl space-y-5 px-4 py-8">
      <div className="flex items-center justify-between gap-3 print:hidden">
        <Logo />
        {summary.data && !unavailable ? (
          <Button type="button" variant="outline" onClick={() => window.print()}><Printer aria-hidden /> Print</Button>
        ) : null}
      </div>
      {unavailable ? (
        <p role="alert" className="rounded-xl border bg-card p-5 text-sm">This summary link is invalid, expired, or revoked.</p>
      ) : summary.isError ? (
        <ErrorState error={summary.error} onRetry={() => summary.refetch()} />
      ) : summary.data ? (
        <DoctorSummarySheet summary={summary.data} />
      ) : (
        <p role="status" className="text-sm text-muted-foreground">Opening shared summary…</p>
      )}
    </main>
  )
}

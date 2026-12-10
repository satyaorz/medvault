"use client"

import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useEffect, useRef } from "react"

import { useSummary } from "@/hooks/use-profiles"
import { api } from "@/lib/api"
import { POLL_INTERVAL_MS } from "@/lib/constants"
import { qk } from "@/lib/query-keys"

export function useRecordInsights(profileId: string) {
  const summary = useSummary(profileId)
  const processing = summary.data?.counts.processing ?? 0
  const wasProcessing = useRef(false)
  const queryClient = useQueryClient()

  useEffect(() => {
    if (wasProcessing.current && processing === 0) {
      void queryClient.invalidateQueries({ queryKey: qk.insights(profileId) })
    }
    wasProcessing.current = processing > 0
  }, [processing, profileId, queryClient])

  return useQuery({
    queryKey: qk.insights(profileId),
    queryFn: () => api.insights(profileId),
    staleTime: 0,
    refetchInterval: processing > 0 ? POLL_INTERVAL_MS : false,
  })
}

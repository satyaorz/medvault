import type { Metadata } from "next"

import { InsightsView } from "@/components/record-tools/insights-view"

export const metadata: Metadata = { title: "Record changes" }

export default async function Page({ params }: PageProps<"/p/[profileId]/insights">) {
  const { profileId } = await params
  return <InsightsView key={profileId} profileId={profileId} />
}

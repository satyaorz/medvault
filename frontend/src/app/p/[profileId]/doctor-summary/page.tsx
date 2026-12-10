import type { Metadata } from "next"

import { DoctorSummaryView } from "@/components/record-tools/doctor-summary-view"

export const metadata: Metadata = { title: "Doctor summary" }

export default async function Page({ params }: PageProps<"/p/[profileId]/doctor-summary">) {
  const { profileId } = await params
  return <DoctorSummaryView key={profileId} profileId={profileId} />
}

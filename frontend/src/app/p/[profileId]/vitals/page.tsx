import type { Metadata } from "next"

import { VitalsView } from "@/components/vitals/vitals-view"

export const metadata: Metadata = { title: "Vitals" }

export default async function Page({ params }: PageProps<"/p/[profileId]/vitals">) {
  const { profileId } = await params
  return <VitalsView key={profileId} profileId={profileId} />
}

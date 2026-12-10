import type { Metadata } from "next"

import { CopilotView } from "@/components/record-tools/copilot-view"

export const metadata: Metadata = { title: "Record copilot" }

export default async function Page({ params }: PageProps<"/p/[profileId]/copilot">) {
  const { profileId } = await params
  return <CopilotView key={profileId} profileId={profileId} />
}

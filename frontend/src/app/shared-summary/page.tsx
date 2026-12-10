import type { Metadata } from "next"

import { SharedSummaryView } from "@/components/record-tools/shared-summary-view"

export const metadata: Metadata = {
  title: "Shared doctor summary",
  robots: { index: false, follow: false },
  referrer: "no-referrer",
}

export default function Page() {
  return <SharedSummaryView />
}

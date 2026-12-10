"use client"

import { useMutation } from "@tanstack/react-query"
import { ArrowUp, Loader2 } from "lucide-react"
import { useState, type FormEvent } from "react"

import { ErrorState } from "@/components/common/error-state"
import { PageHeader } from "@/components/common/page-header"
import { RecordSources } from "@/components/record-tools/record-sources"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { Label } from "@/components/ui/label"
import { Textarea } from "@/components/ui/textarea"
import { api } from "@/lib/api"

const examples = ["What are my latest lab results?", "What medications am I taking?", "Are there any allergy conflicts?"]

export function CopilotView({ profileId }: { profileId: string }) {
  const [question, setQuestion] = useState("")
  const ask = useMutation({ mutationFn: (text: string) => api.askRecords(profileId, text) })

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (question.trim()) ask.mutate(question.trim())
  }

  return (
    <div className="max-w-3xl space-y-5">
      <PageHeader title="Record copilot" description="Ask about this profile’s records and open the documents behind each answer." />
      <Card>
        <CardContent className="space-y-4">
          <form className="space-y-3" onSubmit={submit}>
            <Label htmlFor="record-question">Your question</Label>
            <Textarea
              id="record-question"
              rows={3}
              maxLength={500}
              required
              placeholder="What was my last hemoglobin result?"
              value={question}
              onChange={(event) => setQuestion(event.target.value)}
            />
            <Button type="submit" disabled={!question.trim() || ask.isPending}>
              {ask.isPending ? <Loader2 className="animate-spin" aria-hidden /> : <ArrowUp aria-hidden />}
              {ask.isPending ? "Searching…" : "Ask records"}
            </Button>
          </form>
          <div className="flex flex-wrap gap-2">
            {examples.map((example) => (
              <Button key={example} type="button" size="sm" variant="outline" disabled={ask.isPending}
                onClick={() => { setQuestion(example); ask.mutate(example) }}>
                {example}
              </Button>
            ))}
          </div>
        </CardContent>
      </Card>
      {ask.isError ? <ErrorState error={ask.error} title="Couldn’t search records" onRetry={() => ask.mutate(ask.variables)} /> : null}
      {ask.data ? (
        <section className="space-y-3" aria-live="polite" aria-label="Copilot answer">
          <p className="font-medium">{ask.data.answer}</p>
          {ask.data.evidence.map((item, index) => (
            <Card key={`${item.label}-${item.sources[0]?.document_id}-${index}`} className="py-4">
              <CardContent className="space-y-2">
                <h2 className="font-medium wrap-break-word">{item.label}</h2>
                {item.detail ? <p className="text-sm text-muted-foreground wrap-break-word">{item.detail}</p> : null}
                <RecordSources profileId={profileId} sources={item.sources} />
              </CardContent>
            </Card>
          ))}
        </section>
      ) : null}
    </div>
  )
}

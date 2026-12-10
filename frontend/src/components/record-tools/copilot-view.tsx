"use client"

import { useMutation } from "@tanstack/react-query"
import { ArrowUp, Loader2 } from "lucide-react"
import { useEffect, useRef, useState, type FormEvent } from "react"

import { ErrorState } from "@/components/common/error-state"
import { PageHeader } from "@/components/common/page-header"
import { RecordSources } from "@/components/record-tools/record-sources"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { Label } from "@/components/ui/label"
import { Textarea } from "@/components/ui/textarea"
import { api } from "@/lib/api"
import type { CopilotAnswer } from "@/lib/types"

const examples = ["What are my latest lab results?", "What medications am I taking?", "Are there any allergy conflicts?"]

interface Turn {
  question: string
  answer: CopilotAnswer
}

export function CopilotView({ profileId }: { profileId: string }) {
  const [question, setQuestion] = useState("")
  const [turns, setTurns] = useState<Turn[]>([])
  const end = useRef<HTMLDivElement>(null)
  const ask = useMutation({
    mutationFn: (text: string) => api.askRecords(profileId, text, turns.slice(-4).map((turn) => turn.question)),
    onSuccess: (answer, text) => {
      setTurns((previous) => [...previous, { question: text, answer }])
      setQuestion("")
    },
  })

  useEffect(() => {
    if (turns.length || ask.isPending) end.current?.scrollIntoView({ block: "nearest" })
  }, [turns.length, ask.isPending])

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (question.trim() && !ask.isPending) ask.mutate(question.trim())
  }

  function newChat() {
    setTurns([])
    setQuestion("")
    ask.reset()
  }

  return (
    <div className="max-w-3xl space-y-5">
      <PageHeader
        title="Record copilot"
        description="Ask about this profile’s records, follow up, and open the documents behind each answer."
        actions={turns.length > 0 ? <Button variant="outline" disabled={ask.isPending} onClick={newChat}>New chat</Button> : null}
      />
      {turns.length > 0 || ask.isPending ? (
        <section role="log" aria-label="Conversation" className="space-y-5">
          {turns.map((turn, index) => (
            <div key={index} className="space-y-3">
              <p className="ml-auto max-w-[85%] rounded-xl bg-primary px-4 py-2 text-sm whitespace-pre-wrap wrap-break-word text-primary-foreground">
                <span className="sr-only">You </span>{turn.question}
              </p>
              <Card className="py-4">
                <CardContent className="space-y-3">
                  <p className="text-xs font-medium text-muted-foreground">
                    {turn.answer.model ? `Local AI · ${turn.answer.model}` : "Record search"}
                  </p>
                  <p className="text-sm whitespace-pre-wrap wrap-break-word">{turn.answer.answer}</p>
                  {turn.answer.evidence.length > 0 ? (
                    <details open={!turn.answer.model} className="rounded-lg border bg-muted/30">
                      <summary className="cursor-pointer px-3 py-2 text-sm font-medium text-muted-foreground">
                        Sources ({turn.answer.evidence.length})
                      </summary>
                      <ol aria-label="Source evidence" className="divide-y border-t px-3">
                        {turn.answer.evidence.map((item, i) => (
                          <li key={i} className="space-y-1 py-2 text-sm">
                            <p className="font-medium wrap-break-word">{turn.answer.model ? `[${i + 1}] ` : ""}{item.label}</p>
                            {item.detail ? <p className="text-muted-foreground wrap-break-word">{item.detail}</p> : null}
                            <RecordSources profileId={profileId} sources={item.sources} />
                          </li>
                        ))}
                      </ol>
                    </details>
                  ) : null}
                </CardContent>
              </Card>
            </div>
          ))}
          {ask.isPending ? <p className="text-sm text-muted-foreground">Preparing a reply to “{ask.variables}”…</p> : null}
        </section>
      ) : null}
      {ask.isError ? <ErrorState error={ask.error} title="Couldn’t get an answer" onRetry={() => ask.mutate(ask.variables)} /> : null}
      <Card>
        <CardContent className="space-y-4">
          <form className="space-y-3" onSubmit={submit}>
            <Label htmlFor="record-question">{turns.length ? "Follow-up question" : "Your question"}</Label>
            <Textarea
              id="record-question"
              rows={3}
              maxLength={500}
              required
              disabled={ask.isPending}
              placeholder={turns.length ? "Ask a follow-up…" : "What was my last hemoglobin result?"}
              value={question}
              onChange={(event) => setQuestion(event.target.value)}
            />
            <Button type="submit" disabled={!question.trim() || ask.isPending}>
              {ask.isPending ? <Loader2 className="animate-spin" aria-hidden /> : <ArrowUp aria-hidden />}
              {ask.isPending ? "Waiting…" : "Send"}
            </Button>
          </form>
          {turns.length === 0 && !ask.isPending ? <div className="flex flex-wrap gap-2">
            {examples.map((example) => (
              <Button key={example} type="button" size="sm" variant="outline"
                onClick={() => { setQuestion(example); ask.mutate(example) }}>
                {example}
              </Button>
            ))}
          </div> : null}
        </CardContent>
      </Card>
      <div ref={end} />
    </div>
  )
}

'use client';

import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { usePrivacy } from '@/components/privacy/Privacy';
import { ASK_ASSISTANT, gqlRequest } from '@/lib/graphql-client';
import { ApiError } from '@/lib/http';
import { ASK_TIMEOUT_MS, type AssistantReply } from '@/lib/assistant';

/** One question at a time: the answer replaces the previous one. */
export function useAssistant() {
  const [asked, setAsked] = useState<string | null>(null);
  const [reply, setReply] = useState<AssistantReply | null>(null);
  // Private facts stay hidden unless the visitor turned them on, and the answer has
  // to agree with what the cards beside it show.
  const { revealed } = usePrivacy();

  const ask = useMutation({
    mutationFn: async (question: string) => {
      const controller = new AbortController();
      const timer = setTimeout(() => controller.abort(), ASK_TIMEOUT_MS);
      try {
        const data = await gqlRequest<{ askAssistant: AssistantReply }>(
          ASK_ASSISTANT,
          { question },
          {
            headers: revealed ? { 'X-Reveal-Private': 'true' } : undefined,
            signal: controller.signal,
          },
        );
        return data.askAssistant;
      } catch (err) {
        // The request was abandoned here, not refused there: say so instead of
        // reporting the network error an abort looks like.
        if (controller.signal.aborted) {
          throw new ApiError('The assistant did not answer in time.', 0, 'ASSISTANT_TIMEOUT');
        }
        throw err;
      } finally {
        clearTimeout(timer);
      }
    },
    onSuccess: (answer, question) => {
      setReply(answer);
      setAsked(question);
    },
  });

  return {
    ask,
    askQuestion: (question: string) => {
      setReply(null);
      setAsked(null);
      ask.mutate(question);
    },
    /** The question the visible answer belongs to. */
    asked,
    reply,
    clear: () => {
      ask.reset();
      setReply(null);
      setAsked(null);
    },
  };
}

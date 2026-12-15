'use client';

import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { ASK_ASSISTANT, gqlRequest } from '@/lib/graphql-client';
import type { AssistantReply } from '@/lib/assistant';

/** One question at a time: the answer replaces the previous one. */
export function useAssistant() {
  const [asked, setAsked] = useState<string | null>(null);
  const [reply, setReply] = useState<AssistantReply | null>(null);

  const ask = useMutation({
    mutationFn: async (question: string) => {
      const data = await gqlRequest<{ askAssistant: AssistantReply }>(ASK_ASSISTANT, { question });
      return data.askAssistant;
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

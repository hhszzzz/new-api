import { createFileRoute, redirect } from '@tanstack/react-router'

export const Route = createFileRoute('/_authenticated/prompt-audit/wordlists')({
  beforeLoad: () => {
    throw redirect({ to: '/sensitive-words', replace: true })
  },
})

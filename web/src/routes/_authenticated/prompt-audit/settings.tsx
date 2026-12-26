import { createFileRoute, redirect } from '@tanstack/react-router'

export const Route = createFileRoute('/_authenticated/prompt-audit/settings')({
  beforeLoad: () => {
    throw redirect({ to: '/content-moderation/settings', replace: true })
  },
})

import { createFileRoute, redirect } from '@tanstack/react-router'

export const Route = createFileRoute('/_authenticated/prompt-audit/storage')({
  beforeLoad: () => {
    throw redirect({ to: '/content-moderation/storage', replace: true })
  },
})

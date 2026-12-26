import { createFileRoute, redirect } from '@tanstack/react-router'

export const Route = createFileRoute('/_authenticated/prompt-audit/')({
  beforeLoad: () => {
    throw redirect({ to: '/content-moderation', replace: true })
  },
})

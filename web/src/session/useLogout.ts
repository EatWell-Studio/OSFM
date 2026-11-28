import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from 'react-router'
import { ApiError, apiFetch } from '@/lib/api'
import { loginPath } from '@/lib/next'
import { forgetPrivateData } from '@/pwa/privateCaches'
import { sessionQueryKey } from './session'

/** What the sign-in page is told when the app goes there after the session ended on purpose. */
export interface SignedOutState {
  /** The member left the circle (T038): the page says so. */
  left?: boolean
}

/**
 * Returns what the app does once this device's session has ended on purpose (signing out, leaving the circle): it
 * forgets everything it fetched — the service worker's caches of map data and tiles (the next person on a shared
 * device must not see them), then the queries — and goes to the sign-in page, without a `next` to return to.
 */
export function useForgetSession(): (state?: SignedOutState) => Promise<void> {
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  return async (state) => {
    await forgetPrivateData().catch(() => undefined)
    queryClient.removeQueries()
    queryClient.setQueryData(sessionQueryKey, null)
    void navigate(loginPath, { replace: true, state })
  }
}

/**
 * Signs out: POST /api/osfm/logout ends this device's session (the member's other devices stay signed in), then the
 * app forgets everything it fetched and goes to the sign-in page (useForgetSession).
 */
export function useLogout() {
  const forget = useForgetSession()
  return useMutation({
    mutationFn: async () => {
      const response = await apiFetch('/logout', { method: 'POST' })
      // 401: the session had ended already; the server has told the browser to drop the cookie either way.
      if (!response.ok && response.status !== 401) {
        throw new ApiError(response.status, '/logout')
      }
    },
    onSuccess: () => forget(),
  })
}

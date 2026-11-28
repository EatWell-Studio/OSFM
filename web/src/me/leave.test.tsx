import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createMemoryRouter } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { App } from '@/App'
import { zhCN } from '@/i18n/resources'
import { createQueryClient } from '@/lib/queryClient'
import { routes } from '@/routes'
import type { Me } from '@/session/session'

// Made-up values only.
const member: Me = { uuid: '0190a1b2-0000-7000-8000-000000000002', displayName: 'Test Member', role: 'member' }
const maintainer: Me = { ...member, role: 'maintainer' }
const t = zhCN.leave

type Handler = (init?: RequestInit) => Response

/**
 * Stubs fetch: the session (until the member has left), the credentials (fresh or not), and the routes in handlers by
 * "METHOD path"; anything else is 404.
 */
function stubServer(me: Me, fresh: boolean, handlers: Record<string, Handler>) {
  let left = false
  const fetchMock = vi.fn<typeof fetch>((input, init) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
    const method = init?.method ?? 'GET'
    if (url === '/api/osfm/me') {
      return Promise.resolve(left ? Response.json({ status: 401 }, { status: 401 }) : Response.json(me))
    }
    if (url === '/api/osfm/me/credentials') {
      return Promise.resolve(
        Response.json({
          passkeys: [],
          passwordTotp: { createdAt: '2026-01-01T00:00:00Z', lastUsedAt: null },
          recoveryCodesLeft: 10,
          verifiedUntil: fresh ? new Date(Date.now() + 600_000).toISOString() : null,
        }),
      )
    }
    const handler = handlers[`${method} ${url}`]
    if (!handler) {
      return Promise.resolve(Response.json({}, { status: 404 }))
    }
    const response = handler(init)
    if (url === '/api/osfm/me/leave' && response.ok) {
      left = true
    }
    return Promise.resolve(response)
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

function leaveCalls(fetchMock: ReturnType<typeof stubServer>) {
  return fetchMock.mock.calls.filter(([input]) => input === '/api/osfm/me/leave')
}

async function section() {
  render(<App router={createMemoryRouter(routes, { initialEntries: ['/me'] })} queryClient={createQueryClient()} />)
  return within(await screen.findByRole('region', { name: t.title }))
}

const left = (recommendations: string, deleted: number) => () =>
  Response.json({ recommendations, deletedRecommendations: deleted })

beforeEach(() => {
  localStorage.setItem('osfm.cacheOwner', member.uuid)
})

afterEach(() => {
  localStorage.clear()
})

describe('leaving the circle', () => {
  it('explains both choices, recommends the export, and leaves keeping the recommendations', async () => {
    const fetchMock = stubServer(member, true, { 'POST /api/osfm/me/leave': left('keep', 1) })
    const s = await section()
    expect(s.getByText(t.intro)).toBeInTheDocument()
    expect(s.getByText(t.keepHint)).toBeInTheDocument()
    expect(s.getByText(t.deleteHint)).toBeInTheDocument()
    expect(s.getByText(t.exportFirst)).toBeInTheDocument()
    expect(s.getByRole('button', { name: t.export })).toBeInTheDocument()
    expect(s.queryByText(t.maintainerNote)).not.toBeInTheDocument()
    const start = s.getByRole('button', { name: t.start })
    expect(start).toBeDisabled()

    await userEvent.click(s.getByRole('radio', { name: new RegExp(`^${t.keep}`) }))
    await userEvent.click(start)
    expect(s.getByText(t.confirmKeep)).toBeInTheDocument()
    expect(leaveCalls(fetchMock)).toHaveLength(0)
    await userEvent.click(s.getByRole('button', { name: t.confirm }))

    // On the sign-in page, which says so; whose caches they were is forgotten.
    expect(await screen.findByText(t.done)).toBeInTheDocument()
    const [call] = leaveCalls(fetchMock)
    expect(call?.[1]?.body).toBe(JSON.stringify({ recommendations: 'keep' }))
    expect(new Headers(call?.[1]?.headers).get('X-OSFM')).toBe('1')
    expect(localStorage.getItem('osfm.cacheOwner')).toBeNull()
    expect(screen.queryByRole('region', { name: t.title })).not.toBeInTheDocument()
  })

  it('asks to confirm it is you first when the session was not verified recently', async () => {
    const fetchMock = stubServer(member, false, { 'POST /api/osfm/me/leave': left('delete', 3) })
    const s = await section()
    await userEvent.click(s.getByRole('radio', { name: new RegExp(`^${t.delete}`) }))
    await userEvent.click(s.getByRole('button', { name: t.start }))
    expect(s.getByText(t.confirmDelete)).toBeInTheDocument()
    await userEvent.click(s.getByRole('button', { name: t.confirm }))
    expect(await s.findByRole('region', { name: zhCN.auth.credentials.verify.title })).toBeInTheDocument()
    expect(leaveCalls(fetchMock)).toHaveLength(0)
  })

  it('tells the last maintainer why they cannot leave, and stays', async () => {
    stubServer(maintainer, true, {
      'POST /api/osfm/me/leave': () =>
        Response.json({ status: 409, code: 'last_maintainer', message: '', data: {} }, { status: 409 }),
    })
    const s = await section()
    expect(s.getByText(t.maintainerNote)).toBeInTheDocument()
    await userEvent.click(s.getByRole('radio', { name: new RegExp(`^${t.keep}`) }))
    await userEvent.click(s.getByRole('button', { name: t.start }))
    await userEvent.click(s.getByRole('button', { name: t.confirm }))
    expect(await s.findByRole('alert')).toHaveTextContent(t.errors.lastMaintainer)
    await waitFor(() => {
      expect(localStorage.getItem('osfm.cacheOwner')).toBe(member.uuid)
    })
  })

  it('cancels the confirmation without asking the server', async () => {
    const fetchMock = stubServer(member, true, { 'POST /api/osfm/me/leave': left('keep', 0) })
    const s = await section()
    await userEvent.click(s.getByRole('radio', { name: new RegExp(`^${t.keep}`) }))
    await userEvent.click(s.getByRole('button', { name: t.start }))
    await userEvent.click(s.getByRole('button', { name: t.cancel }))
    expect(s.queryByText(t.confirmKeep)).not.toBeInTheDocument()
    expect(s.getByRole('button', { name: t.start })).toBeEnabled()
    expect(leaveCalls(fetchMock)).toHaveLength(0)
  })
})

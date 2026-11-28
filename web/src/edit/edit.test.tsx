import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createMemoryRouter, MemoryRouter } from 'react-router'
import { QueryClientProvider } from '@tanstack/react-query'
import { describe, expect, it, vi } from 'vitest'
import { App } from '@/App'
import { recommendationValuesFrom } from '@/create/recommendationForm'
import { zhCN } from '@/i18n/resources'
import { createQueryClient } from '@/lib/queryClient'
import { RecommendationActions } from '@/place/actions/RecommendationActions'
import type { PlaceCard, RecommendationView } from '@/place/placeApi'
import { routes } from '@/routes'
import type { Revision } from './editApi'
import { aliasList, placeEditProblems, placeEditValuesFrom, toEditPlaceRequest } from './placeEdit'
import { signatureLabel, versionsOf } from './recommendationEdit'

// Made-up data only.
const place = '0190a1b2-0000-7000-8000-00000000b001'
const other = '0190a1b2-0000-7000-8000-00000000b002'
const recUuid = '0190a1b2-0000-7000-8000-00000000c001'
const member = { uuid: '0190a1b2-0000-7000-8000-000000000001', displayName: 'Test Member', role: 'member' }
const maintainer = { uuid: '0190a1b2-0000-7000-8000-000000000002', displayName: 'Test Keeper', role: 'maintainer' }
const t = zhCN.edit
const create = zhCN.create
const common = zhCN.common

function rec(overrides: Partial<RecommendationView> = {}): RecommendationView {
  return {
    uuid: recUuid,
    displayName: 'Test Pen Name',
    attitude: 'good',
    text: 'Test current text',
    dishes: ['Test dish'],
    timeSlots: ['lunch'],
    season: '',
    sources: [{ url: 'https://example.test/source', kind: 'chat', excerpt: 'Test words' }],
    createdAt: '2026-11-01T10:00:00Z',
    updatedAt: '2026-11-03T10:00:00Z',
    isMine: false,
    ...overrides,
  }
}

function card(overrides: Partial<PlaceCard> = {}): PlaceCard {
  return {
    uuid: place,
    name: 'Test Noodle House',
    aliases: ['Test Noodles'],
    lat: 0.34,
    lon: 7.06,
    precision: 'exact',
    positionNote: 'Test corner',
    landmark: { type: 'place', place: { uuid: other, name: 'Test Station' } },
    category: 'restaurant',
    cuisine: ['noodle'],
    city: 'example-bay',
    counts: { mustTry: 0, good: 1, ok: 0, avoid: 0 },
    recommendations: [rec()],
    ...overrides,
  }
}

const revisions: Revision[] = [
  {
    uuid: '0190a1b2-0000-7000-8000-00000000d002',
    createdAt: '2026-11-03T10:00:00Z',
    editorRole: 'maintainer',
    content: { attitude: 'ok', text: 'Test second text', dishes: [], timeSlots: [], season: '', sources: [] },
  },
  {
    uuid: '0190a1b2-0000-7000-8000-00000000d001',
    createdAt: '2026-11-02T10:00:00Z',
    editorRole: 'author',
    content: { attitude: 'avoid', text: 'Test first text', dishes: [], timeSlots: [], season: '', sources: [] },
  },
]

describe('the place form', () => {
  it('starts from the card and sends only what changed', () => {
    const initial = placeEditValuesFrom(card())
    expect(initial.place.landmark).toEqual({ type: 'place', place: other })
    expect(initial.aliases).toBe('Test Noodles')
    expect(toEditPlaceRequest(initial, initial, null)).toEqual({})

    const changed = {
      place: { ...initial.place, name: ' Test Noodle Hall ', cuisine: ['dumpling' as const, 'noodle' as const] },
      aliases: 'Test Noodles\n Test Hall \n\nTest Hall',
    }
    expect(toEditPlaceRequest(initial, changed, null)).toEqual({
      name: 'Test Noodle Hall',
      aliases: ['Test Noodles', 'Test Hall'],
      cuisine: ['dumpling', 'noodle'],
    })
    expect(
      toEditPlaceRequest(initial, { ...initial, place: { ...initial.place, landmark: { type: 'none' } } }, null),
    ).toEqual({ landmark: { type: 'none' } })
    expect(toEditPlaceRequest(initial, initial, { lat: 0.341, lon: 7.061, source: 'crosshair' })).toEqual({
      lat: 0.341,
      lon: 7.061,
      sourceCoord: { crs: 'wgs84', source: 'crosshair' },
    })
  })

  it('keeps a landmark the member does not see unless they set one', () => {
    const initial = placeEditValuesFrom(card({ landmark: undefined }))
    expect(initial.place.landmark).toEqual({ type: 'none' })
    expect(toEditPlaceRequest(initial, initial, null)).toEqual({})
  })

  it('checks the values as a new place', () => {
    const initial = placeEditValuesFrom(card())
    expect(placeEditProblems(initial)).toEqual({})
    expect(placeEditProblems({ ...initial, place: { ...initial.place, name: ' ' } })).toEqual({ name: 'required' })
    const many = Array.from({ length: 11 }, (_, i) => `Test ${String(i)}`).join('\n')
    expect(placeEditProblems({ ...initial, aliases: many })).toEqual({ aliases: 'tooMany' })
    expect(placeEditProblems({ ...initial, aliases: 'x'.repeat(201) })).toEqual({ aliases: 'tooLong' })
    expect(aliasList(' a \n\nb\na')).toEqual(['a', 'b'])
  })
})

describe('a recommendation to edit', () => {
  const texts = { main: (n: string) => `main ${n}`, pseudonym: (n: string) => `pen ${n}`, left: 'left' }

  it('shows the author which name it is signed with, and anyone else the name only', () => {
    expect(signatureLabel(rec({ isMine: true, displayAs: 'pseudonym' }), texts)).toBe('pen Test Pen Name')
    expect(signatureLabel(rec({ isMine: true, displayAs: 'main' }), texts)).toBe('main Test Pen Name')
    expect(signatureLabel(rec(), texts)).toBe('Test Pen Name')
    expect(signatureLabel(rec({ displayName: '', authorLeft: true }), texts)).toBe('left')
    expect(recommendationValuesFrom(rec({ isMine: true, displayAs: 'pseudonym' })).displayAs).toBe('pseudonym')
  })

  it('has its versions labelled with the edit that made each', () => {
    const versions = versionsOf(rec(), revisions)
    expect(versions.map((v) => [v.content.text, v.editorRole, v.at, v.current])).toEqual([
      ['Test current text', 'maintainer', '2026-11-03T10:00:00Z', true],
      ['Test second text', 'author', '2026-11-02T10:00:00Z', false],
      ['Test first text', null, '2026-11-01T10:00:00Z', false],
    ])
    expect(versionsOf(rec(), [])).toHaveLength(1)
  })
})

interface Stub {
  me?: typeof member
  card?: PlaceCard
  revisions?: Revision[]
  pseudonym?: string
}

/** The API; records the writes. */
function stubServer(stub: Stub) {
  const writes: { url: string; body: unknown }[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn<typeof fetch>((input, init) => {
      const url = input as string
      if (url === '/api/osfm/me') {
        return Promise.resolve(Response.json(stub.me ?? member))
      }
      if (url === '/api/osfm/me/profile') {
        return Promise.resolve(
          Response.json({ displayName: 'Test Member', pseudonym: stub.pseudonym ?? '', externalLinks: [] }),
        )
      }
      if (init?.method === 'POST') {
        writes.push({ url, body: JSON.parse(init.body as string) as unknown })
        return Promise.resolve(Response.json(stub.card ?? {}))
      }
      if (url === `/api/osfm/places/${place}` && stub.card) {
        return Promise.resolve(Response.json(stub.card))
      }
      if (url === `/api/osfm/recommendations/${recUuid}/revisions`) {
        return Promise.resolve(Response.json({ revisions: stub.revisions ?? [] }))
      }
      return Promise.resolve(Response.json({ code: 'not_found' }, { status: 404 }))
    }),
  )
  return writes
}

function renderAt(path: string) {
  const router = createMemoryRouter(routes, { initialEntries: [path] })
  const queryClient = createQueryClient()
  queryClient.setDefaultOptions({ queries: { retry: false } })
  render(<App router={router} queryClient={queryClient} />)
  return router
}

const editPath = `/p/${place}/r/${recUuid}/edit`

describe('/p/:place/r/:rec/edit', () => {
  it('lets the author edit, with the signature fixed and the visibility theirs', async () => {
    const user = userEvent.setup()
    const writes = stubServer({
      card: card({ recommendations: [rec({ isMine: true, displayAs: 'pseudonym', visibility: 'private' })] }),
      pseudonym: 'Test Pen Name',
    })
    const router = renderAt(editPath)
    expect(await screen.findByText(create.recommendation.signedPseudonym.replace('{{name}}', 'Test Pen Name')))
    expect(screen.getByLabelText(create.recommendation.text)).toHaveValue('Test current text')
    expect(screen.getByRole('radio', { name: common.visibility.private })).toBeChecked()
    expect(screen.queryByRole('radio', { name: common.signature.main })).not.toBeInTheDocument()
    await user.clear(screen.getByLabelText(create.recommendation.text))
    await user.type(screen.getByLabelText(create.recommendation.text), 'Test new text')
    await user.click(screen.getByRole('radio', { name: common.visibility.circle }))
    await user.click(screen.getByRole('button', { name: t.recommendation.save }))
    await waitFor(() => {
      expect(router.state.location.pathname).toBe(`/p/${place}`)
    })
    expect(writes).toHaveLength(1)
    expect(writes[0]?.url).toBe(`/api/osfm/recommendations/${recUuid}`)
    const body = writes[0]?.body as Record<string, unknown>
    expect(body.text).toBe('Test new text')
    expect(body.visibility).toBe('circle')
    expect(body).not.toHaveProperty('displayAs')
  })

  it("lets a maintainer edit someone else's, without the visibility and the signature kind", async () => {
    const user = userEvent.setup()
    const writes = stubServer({ me: maintainer, card: card() })
    renderAt(editPath)
    expect(await screen.findByText(t.recommendation.asMaintainer)).toBeInTheDocument()
    expect(screen.getByText('Test Pen Name')).toBeInTheDocument()
    expect(screen.queryByText(new RegExp(create.recommendation.signedPseudonym.split('{{')[0] ?? ''))).toBeNull()
    expect(screen.queryByRole('radio', { name: common.visibility.private })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: t.recommendation.save }))
    await waitFor(() => {
      expect(writes).toHaveLength(1)
    })
    const body = writes[0]?.body as Record<string, unknown>
    expect(body).not.toHaveProperty('visibility')
    expect(body).not.toHaveProperty('displayAs')
  })

  it("does not let a member edit someone else's", async () => {
    stubServer({ card: card() })
    renderAt(editPath)
    expect(await screen.findByText(t.recommendation.notAllowed)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: t.recommendation.save })).not.toBeInTheDocument()
  })

  it('says when the recommendation is not on the card', async () => {
    stubServer({ card: card({ recommendations: [] }) })
    renderAt(editPath)
    expect(await screen.findByText(t.recommendation.notFound)).toBeInTheDocument()
  })
})

describe('/p/:place/r/:rec/history', () => {
  it('lists every version with the role that made it and no names of editors', async () => {
    stubServer({ card: card(), revisions })
    renderAt(`/p/${place}/r/${recUuid}/history`)
    const list = await screen.findByRole('list', { name: t.history.versions })
    const items = Array.from(list.children)
    expect(items).toHaveLength(3)
    expect(items[0]).toHaveTextContent('Test current text')
    expect(items[0]).toHaveTextContent(t.history.current)
    expect(items[0]).toHaveTextContent(t.history.byMaintainer.split(' ')[0] ?? '')
    expect(items[1]).toHaveTextContent('Test second text')
    expect(items[1]).toHaveTextContent(t.history.byAuthor.split(' ')[0] ?? '')
    expect(items[2]).toHaveTextContent('Test first text')
    expect(items[2]).toHaveTextContent(t.history.written.split(' ')[0] ?? '')
    expect(document.body).not.toHaveTextContent('Test Keeper')
  })
})

/** The card's slot for rec, as the member me sees it. */
function renderSlot(me: typeof member, view: RecommendationView) {
  stubServer({ me, card: card({ recommendations: [view] }) })
  const queryClient = createQueryClient()
  queryClient.setDefaultOptions({ queries: { retry: false } })
  render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>
        <RecommendationActions place={card({ recommendations: [view] })} recommendation={view} />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('the card actions of a recommendation', () => {
  it('give its author edit and delete, after a confirmation', async () => {
    const user = userEvent.setup()
    renderSlot(member, rec({ isMine: true, displayAs: 'main' }))
    expect(await screen.findByRole('link', { name: t.card.edit })).toHaveAttribute('href', editPath)
    await user.click(screen.getByRole('button', { name: t.card.delete }))
    expect(screen.getByText(t.card.deleteConfirm)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: t.card.deleteNo }))
    expect(screen.queryByText(t.card.deleteConfirm)).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: t.card.delete }))
    await user.click(screen.getByRole('button', { name: t.card.deleteYes }))
    await waitFor(() => {
      expect(vi.mocked(fetch).mock.calls.some(([url]) => url === `/api/osfm/recommendations/${recUuid}/delete`)).toBe(
        true,
      )
    })
  })

  it('give maintainers edit and no delete', async () => {
    renderSlot(maintainer, rec())
    expect(await screen.findByRole('link', { name: t.card.edit })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: t.card.delete })).not.toBeInTheDocument()
  })

  it('give other members only the revisions of an edited one', async () => {
    renderSlot(member, rec())
    expect(await screen.findByRole('link', { name: t.card.history })).toHaveAttribute(
      'href',
      `/p/${place}/r/${recUuid}/history`,
    )
    expect(screen.queryByRole('link', { name: t.card.edit })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: t.card.delete })).not.toBeInTheDocument()
  })
})

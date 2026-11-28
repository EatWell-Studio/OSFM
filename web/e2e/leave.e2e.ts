// Leaving the circle on the shared instance (D9, M2-Q10): one member leaves keeping their recommendations, after a
// re-verification the page asks for; another leaves deleting theirs. Each ends on the sign-in page with the device's
// private caches gone and cannot use the API any more. Another member then sees the kept main-name recommendation as
// by a member who left, the pseudonym one unchanged, nothing of the deleted ones, and nothing that names either of them.
// Made-up data only.

import { expect, type Page, test } from '@playwright/test'
import { attachScreenshots, close, type Person, takeProblems } from './support/browser.ts'
import { city, zh } from './support/env.ts'
import { makeSessionStale } from './support/session.ts'
import {
  ApiClient,
  ApiFailure,
  apiAs,
  authenticatorOf,
  createPlace,
  inviteMember,
  newSharedPerson,
  sharedInstance,
  type TestMember,
} from './support/shared.ts'

test.describe.configure({ mode: 'serial' })

const [minLon, minLat, maxLon, maxLat] = city.archive.bbox
// Points in the city, apart from where other specs put their places.
const at = (x: number, y: number) => ({ lat: minLat + (maxLat - minLat) * y, lon: minLon + (maxLon - minLon) * x })

const suffix = Date.now().toString(36)
const pen = `Test Leave Pen ${suffix}`
const t = zh.leave

let keeper: TestMember
let deleter: TestMember
let observer: TestMember
const places = { main: '', pen: '', private: '', deleted: '', deletedPen: '' }
const people: Person[] = []

test.beforeAll(async () => {
  keeper = await inviteMember({ displayName: `Test Leave Keeper ${suffix}` })
  deleter = await inviteMember({ displayName: `Test Leave Deleter ${suffix}` })
  observer = await inviteMember({ displayName: `Test Leave Observer ${suffix}` })
  await apiAs(keeper).post('/me/profile', { pseudonym: pen, externalLinks: [{ url: 'https://example.test/keeper' }] })
  places.main = (
    await createPlace(keeper, {
      name: `Test Leave Dumplings ${suffix}`,
      ...at(0.13, 0.43),
      recommendation: { attitude: 'must_try', text: 'Test kept main text' },
    })
  ).place
  places.pen = (
    await createPlace(keeper, {
      name: `Test Leave Noodles ${suffix}`,
      ...at(0.15, 0.45),
      recommendation: { attitude: 'good', text: 'Test kept pen text', displayAs: 'pseudonym' },
    })
  ).place
  places.private = (
    await createPlace(keeper, {
      name: `Test Leave Secret ${suffix}`,
      ...at(0.17, 0.47),
      recommendation: { attitude: 'ok', text: 'Test kept private text', visibility: 'private' },
    })
  ).place
  places.deleted = (
    await createPlace(deleter, {
      name: `Test Leave Grill ${suffix}`,
      ...at(0.19, 0.49),
      recommendation: { attitude: 'good', text: 'Test deleted main text' },
    })
  ).place
  await apiAs(deleter).post('/me/profile', { pseudonym: `Test Leave Quill ${suffix}` })
  places.deletedPen = (
    await createPlace(deleter, {
      name: `Test Leave Bakery ${suffix}`,
      ...at(0.21, 0.51),
      recommendation: { attitude: 'must_try', text: 'Test deleted pen text', displayAs: 'pseudonym' },
    })
  ).place
})

// eslint-disable-next-line no-empty-pattern -- Playwright needs the fixtures argument destructured
test.afterEach(async ({}, testInfo) => {
  await attachScreenshots(people, testInfo)
  expect(takeProblems(people), 'CSP violations, requests to other origins or page errors').toEqual([])
})

// eslint-disable-next-line no-empty-pattern -- as above
test.afterAll(async ({}, testInfo) => {
  await close(people, testInfo.project.outputDir)
})

/** The leave section of the "me" page. */
function leaveSection(page: Page) {
  return page.getByRole('region', { name: t.title, exact: true })
}

/** The cache entries holding a member's data (the API's and the tiles'), as the page sees them. */
function privateEntries(page: Page): Promise<string[]> {
  return page.evaluate(async () => {
    const out: string[] = []
    if (typeof caches === 'undefined') {
      return out
    }
    for (const name of await caches.keys()) {
      for (const request of await (await caches.open(name)).keys()) {
        const path = new URL(request.url).pathname
        if (path.startsWith('/api/osfm/') || path.startsWith('/tiles/')) {
          out.push(path)
        }
      }
    }
    return out
  })
}

/** Checks that member's session has ended and that their password no longer signs them in. */
async function expectGone(member: TestMember) {
  const ended = await apiAs(member)
    .get('/me')
    .then(() => null)
    .catch((e: unknown) => e)
  expect(ended).toBeInstanceOf(ApiFailure)
  expect((ended as ApiFailure).status).toBe(401)
  await expect(
    new ApiClient(new URL(sharedInstance().baseURL).port).post('/signin/password', {
      loginName: member.loginName,
      password: member.password,
    }),
  ).rejects.toBeInstanceOf(ApiFailure)
}

/** Checks that nothing the observer gets names member: uuid, login name, main name. */
async function expectNotNamed(member: TestMember) {
  const observerAPI = apiAs(observer)
  const bodies = await Promise.all(
    [
      `/places?city=${city.slug}`,
      `/signatures?city=${city.slug}`,
      '/exports/places',
      '/exports/recommendations',
      '/me/export',
      ...Object.values(places).map((p) => `/places/${p}`),
    ].map((path) =>
      observerAPI
        .get(path)
        .then((body) => JSON.stringify(body))
        .catch(() => ''),
    ),
  )
  for (const body of bodies) {
    for (const secret of [member.uuid, member.loginName, member.displayName]) {
      expect(body).not.toContain(secret)
    }
  }
}

test('a member re-verifies and leaves keeping their recommendations', async ({ browser }) => {
  const person = await newSharedPerson(browser, 'leave-keeper', keeper)
  people.push(person)
  const { page, context } = person
  // The observer sees the main name before.
  const before = JSON.stringify(await apiAs(observer).get(`/places/${places.main}`))
  expect(before).toContain(keeper.displayName)

  await page.goto('/')
  await expect(page.getByRole('main')).toBeVisible()
  await makeSessionStale(context, sharedInstance().dataDir)
  await page.goto('/me')
  const section = leaveSection(page)
  await expect(section.getByText(t.exportFirst, { exact: true })).toBeVisible()
  await expect(section.getByRole('button', { name: t.export, exact: true })).toBeVisible()
  await section.getByRole('radio', { name: new RegExp(`^${t.keep}`) }).check()
  await section.getByRole('button', { name: t.start, exact: true }).click()
  await expect(section.getByText(t.confirmKeep, { exact: true })).toBeVisible()
  await section.getByRole('button', { name: t.confirm, exact: true }).click()

  // Ten minutes after the last verification: the page asks for one first, then leaves.
  const panel = page.getByRole('region', { name: zh.auth.credentials.verify.title })
  await expect(panel).toBeVisible()
  await panel.getByLabel(zh.auth.login.password.password, { exact: true }).fill(keeper.password)
  await panel.getByLabel(zh.auth.credentials.verify.code, { exact: true }).fill(await authenticatorOf(keeper).code())
  await panel.getByRole('button', { name: zh.auth.credentials.verify.submit, exact: true }).click()

  await expect(page).toHaveURL(/\/login$/)
  await expect(page.getByText(t.done, { exact: true })).toBeVisible()
  expect(await privateEntries(page)).toEqual([])
  expect((await context.cookies()).find((c) => c.name === 'osfm_session')).toBeUndefined()
  await expectGone(keeper)

  // The main-name recommendation is by a member who left, the pseudonym one keeps the pseudonym, the private one is
  // gone.
  const main = (await apiAs(observer).get(`/places/${places.main}`)) as {
    recommendations: { displayName: string; authorLeft: boolean; externalLinks?: unknown[] }[]
  }
  expect(main.recommendations).toHaveLength(1)
  expect(main.recommendations[0]).toMatchObject({ displayName: '', authorLeft: true })
  expect(main.recommendations[0]?.externalLinks ?? []).toEqual([])
  const penCard = (await apiAs(observer).get(`/places/${places.pen}`)) as {
    recommendations: { displayName: string; authorLeft: boolean }[]
  }
  expect(penCard.recommendations[0]).toMatchObject({ displayName: pen, authorLeft: false })
  await expect(apiAs(observer).get(`/places/${places.private}`)).rejects.toMatchObject({ status: 404 })
  await expectNotNamed(keeper)
})

test('another member sees the kept recommendation as by a member who left', async ({ browser }) => {
  const person = await newSharedPerson(browser, 'leave-observer', observer)
  people.push(person)
  const { page } = person
  await page.goto(`/p/${places.main}`)
  await expect(page.getByText(zh.place.authorLeft, { exact: true })).toBeVisible()
  await expect(page.getByText('Test kept main text')).toBeVisible()
  await expect(page.locator('body')).not.toContainText(keeper.displayName)
  await page.goto(`/p/${places.pen}`)
  await expect(page.getByText(pen, { exact: true })).toBeVisible()
})

test('a member leaves deleting their recommendations', async ({ browser }) => {
  const person = await newSharedPerson(browser, 'leave-deleter', deleter)
  people.push(person)
  const { page, context } = person
  await page.goto('/me')
  const section = leaveSection(page)
  await section.getByRole('radio', { name: new RegExp(`^${t.delete}`) }).check()
  await section.getByRole('button', { name: t.start, exact: true }).click()
  await expect(section.getByText(t.confirmDelete, { exact: true })).toBeVisible()
  // Signed in at the registration a moment ago: no re-verification needed.
  await section.getByRole('button', { name: t.confirm, exact: true }).click()

  await expect(page).toHaveURL(/\/login$/)
  await expect(page.getByText(t.done, { exact: true })).toBeVisible()
  expect(await privateEntries(page)).toEqual([])
  expect((await context.cookies()).find((c) => c.name === 'osfm_session')).toBeUndefined()
  await expectGone(deleter)

  // Nothing of theirs is left anywhere the observer looks.
  for (const place of [places.deleted, places.deletedPen]) {
    await expect(apiAs(observer).get(`/places/${place}`)).rejects.toMatchObject({ status: 404 })
  }
  const exports = JSON.stringify([
    await apiAs(observer).get('/exports/recommendations'),
    await apiAs(observer).get('/exports/places'),
    await apiAs(observer).get(`/places?city=${city.slug}`),
  ])
  for (const text of ['Test deleted main text', 'Test deleted pen text', `Test Leave Quill ${suffix}`]) {
    expect(exports).not.toContain(text)
  }
  await expectNotNamed(deleter)
})

// Editing, revisions and deleting on the shared instance (C5, C6, M2-Q2, M2-Q4, M2-Q9): the author edits their
// recommendation from the card; a maintainer edits it too, which marks it "edited by a maintainer" with a link to the
// revisions and tells the author; another member reads the revisions (roles only, no names) and edits the place; the
// author deletes the recommendation; a maintainer deletes a place with a reason. Made-up data only.

import { expect, type Page, test } from '@playwright/test'
import type { NoticeList, PlaceCard, RecommendationRevisions } from '../src/api/types.gen.ts'
import { attachScreenshots, close, type Person, takeProblems } from './support/browser.ts'
import { city, zh } from './support/env.ts'
import { apiAs, createPlace, inviteMember, newSharedPerson, sharedInstance, type TestMember } from './support/shared.ts'

test.describe.configure({ mode: 'serial' })

const t = zh.edit
/** The beginning of a text with {{date}}: "edited by a maintainer on". */
const before = (text: string) => text.split(' {{')[0] ?? text
const markerName = new RegExp(`^${before(zh.place.editedByMaintainer)}`)
const suffix = Date.now().toString(36)
const placeName = `Test Edit Dumplings ${suffix}`
const doomedName = `Test Edit Doomed ${suffix}`
const firstText = `Test first text ${suffix}, made up`
const authorText = `Test text edited by the author ${suffix}, made up`
const maintainerText = `Test text edited by a maintainer ${suffix}, made up`
const [minLon, minLat, maxLon, maxLat] = city.archive.bbox
// Points in the city, apart from where other specs put their places.
const at = (x: number, y: number) => ({ lat: minLat + (maxLat - minLat) * y, lon: minLon + (maxLon - minLon) * x })

let placeLat = 0
let placeLon = 0
let author: TestMember
let neighbour: TestMember
let created: { place: string; recommendation: string }
let doomed: { place: string; recommendation: string }
let authorPhone: Person
let neighbourPhone: Person
let maintainerPhone: Person

test.beforeAll(async ({ browser }) => {
  author = await inviteMember()
  neighbour = await inviteMember()
  const point = at(0.19, 0.63)
  created = await createPlace(author, {
    name: placeName,
    ...point,
    recommendation: { attitude: 'good', text: firstText },
  })
  const before = (await apiAs(author).get(`/places/${created.place}`)) as PlaceCard
  placeLat = before.lat
  placeLon = before.lon
  // The neighbour's recommendation keeps the place on the map once the author's is deleted.
  await apiAs(neighbour).post(`/places/${created.place}/recommendations`, {
    attitude: 'ok',
    text: 'Test neighbour text, made up',
  })
  doomed = await createPlace(neighbour, {
    name: doomedName,
    ...at(0.23, 0.66),
    recommendation: { attitude: 'ok', text: 'Test doomed text, made up' },
  })
  authorPhone = await newSharedPerson(browser, 'edit-author', author)
  neighbourPhone = await newSharedPerson(browser, 'edit-neighbour', neighbour)
  maintainerPhone = await newSharedPerson(browser, 'edit-maintainer', sharedInstance().maintainer)
})

// eslint-disable-next-line no-empty-pattern -- Playwright needs the fixtures argument destructured
test.afterEach(async ({}, testInfo) => {
  const people = [authorPhone, neighbourPhone, maintainerPhone]
  await attachScreenshots(people, testInfo)
  expect(takeProblems(people), 'CSP violations, requests to other origins or page errors').toEqual([])
})

// eslint-disable-next-line no-empty-pattern -- as above
test.afterAll(async ({}, testInfo) => {
  await close([authorPhone, neighbourPhone, maintainerPhone], testInfo.project.outputDir)
})

function recOnCard(page: Page) {
  return page.locator(`#rec-${created.recommendation}`)
}

async function revisions(member: TestMember): Promise<RecommendationRevisions> {
  return (await apiAs(member).get(`/recommendations/${created.recommendation}/revisions`)) as RecommendationRevisions
}

/** Replaces the text of the edit form and saves; back on the card. */
async function editText(page: Page, text: string) {
  await expect(page.getByRole('heading', { level: 1, name: t.recommendation.title, exact: true })).toBeVisible()
  const field = page.getByLabel(zh.create.recommendation.text, { exact: true })
  await expect(field).not.toHaveValue('')
  await field.fill(text)
  await page.getByRole('button', { name: t.recommendation.save, exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/p/${created.place}(\\?|$)`))
}

test('the author edits their recommendation from the card', async () => {
  const { page } = authorPhone
  await page.goto(`/p/${created.place}`)
  const rec = recOnCard(page)
  await expect(rec).toContainText(firstText)
  await rec.getByRole('link', { name: t.card.edit, exact: true }).click()
  // The signature is fixed and says which name it is (the author's own recommendation only).
  await expect(
    page.getByText(zh.create.recommendation.signedMain.replace('{{name}}', author.displayName), { exact: true }),
  ).toBeVisible()
  await editText(page, authorText)
  await expect(recOnCard(page)).toContainText(authorText)

  const list = await revisions(neighbour)
  expect(list.revisions.map((r) => [r.editorRole, r.content.text])).toEqual([['author', firstText]])
})

test('a maintainer edits it: the card marks it and the author is told', async () => {
  const { page } = maintainerPhone
  await page.goto(`/p/${created.place}`)
  await recOnCard(page).getByRole('link', { name: t.card.edit, exact: true }).click()
  await expect(page.getByText(t.recommendation.asMaintainer, { exact: true })).toBeVisible()
  // The maintainer sees the name only, not which kind of name it is, and no visibility.
  await expect(page.getByText(author.displayName, { exact: true })).toBeVisible()
  await expect(page.getByRole('radio', { name: zh.common.visibility.private, exact: true })).toHaveCount(0)
  await editText(page, maintainerText)
  const marker = recOnCard(page).getByRole('link', { name: markerName })
  await expect(marker).toBeVisible()
  await expect(marker).toHaveAttribute('href', `/p/${created.place}/r/${created.recommendation}/history`)

  const notices = (await apiAs(author).get('/me/notices')) as NoticeList
  const notice = notices.notices.find((n) => n.kind === 'maintainer_edited')
  expect(notice?.target?.recommendation).toBe(created.recommendation)
  expect(JSON.stringify(notices)).not.toContain(sharedInstance().maintainer.uuid)

  // The author's notice leads to the revisions.
  await authorPhone.page.goto('/me')
  await authorPhone.page
    .getByRole('link', { name: zh.notices.kind.maintainer_edited.target.replace('{{place}}', placeName) })
    .click()
  await expect(authorPhone.page).toHaveURL(new RegExp(`/r/${created.recommendation}/history$`))
  await expect(authorPhone.page.getByRole('heading', { level: 1, name: t.history.title, exact: true })).toBeVisible()
})

test('another member reads the revisions: every version, with roles and no names', async () => {
  const { page } = neighbourPhone
  await page.goto(`/p/${created.place}`)
  await recOnCard(page).getByRole('link', { name: markerName }).click()
  const versions = page.getByRole('list', { name: t.history.versions, exact: true }).locator(':scope > li')
  await expect(versions).toHaveCount(3)
  await expect(versions.nth(0)).toContainText(maintainerText)
  await expect(versions.nth(0)).toContainText(t.history.current)
  await expect(versions.nth(0)).toContainText(before(t.history.byMaintainer))
  await expect(versions.nth(1)).toContainText(authorText)
  await expect(versions.nth(1)).toContainText(before(t.history.byAuthor))
  await expect(versions.nth(2)).toContainText(firstText)
  await expect(versions.nth(2)).toContainText(before(t.history.written))
  await expect(page.locator('main')).not.toContainText(sharedInstance().maintainer.displayName)
  const list = await revisions(neighbour)
  expect(JSON.stringify(list)).not.toContain(sharedInstance().maintainer.uuid)
  expect(JSON.stringify(list)).not.toContain('displayAs')
})

test('another member edits the place', async () => {
  const { page } = neighbourPhone
  await page.goto(`/p/${created.place}`)
  await page.getByRole('link', { name: t.card.editPlace, exact: true }).click()
  await expect(page.getByRole('heading', { level: 1, name: t.place.title, exact: true })).toBeVisible()
  // The position is moved with the crosshair of a new place; here it is confirmed where it is.
  await page.getByRole('button', { name: t.place.move, exact: true }).click()
  await page.getByRole('button', { name: zh.create.pin.next, exact: true }).click()
  await expect(page.getByText(t.place.positionMoved, { exact: true })).toBeVisible()
  await page.getByLabel(zh.create.place.positionNote, { exact: true }).fill('Test by the side door, made up')
  await page.getByLabel(t.place.aliases, { exact: true }).fill(`Test Dumpling Corner ${suffix}`)
  await page.getByRole('button', { name: t.place.save, exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/p/${created.place}(\\?|$)`))
  await expect(page.getByText('Test by the side door, made up', { exact: true })).toBeVisible()
  const card = (await apiAs(author).get(`/places/${created.place}`)) as PlaceCard
  expect(card.positionNote).toBe('Test by the side door, made up')
  expect(card.aliases).toEqual([`Test Dumpling Corner ${suffix}`])
  expect([card.lat, card.lon]).toEqual([placeLat, placeLon])
})

test('the author deletes their recommendation after confirming', async () => {
  const { page } = authorPhone
  await page.goto(`/p/${created.place}`)
  const rec = recOnCard(page)
  await expect(rec).toContainText(maintainerText)
  // The maintainer has no delete on the card.
  await maintainerPhone.page.goto(`/p/${created.place}`)
  await expect(recOnCard(maintainerPhone.page)).toContainText(maintainerText)
  await expect(recOnCard(maintainerPhone.page).getByRole('button', { name: t.card.delete, exact: true })).toHaveCount(0)

  await rec.getByRole('button', { name: t.card.delete, exact: true }).click()
  await expect(rec.getByText(t.card.deleteConfirm, { exact: true })).toBeVisible()
  await rec.getByRole('button', { name: t.card.deleteYes, exact: true }).click()
  await expect(rec).toHaveCount(0)
  await expect(page.getByRole('heading', { name: placeName, exact: true })).toBeVisible()

  const card = (await apiAs(neighbour).get(`/places/${created.place}`)) as PlaceCard
  expect(card.recommendations.map((r) => r.uuid)).not.toContain(created.recommendation)
  expect(card.counts).toMatchObject({ good: 0, ok: 1 })
})

test('a maintainer deletes a place with a reason', async () => {
  const { page } = maintainerPhone
  await page.goto(`/p/${doomed.place}/edit`)
  await page.getByRole('button', { name: t.place.delete.action, exact: true }).click()
  const confirm = page.getByRole('button', { name: t.place.delete.confirm, exact: true })
  await expect(confirm).toBeDisabled()
  await page.getByLabel(t.place.delete.reason, { exact: true }).fill('Test duplicate, made up')
  await confirm.click()
  await expect(page).toHaveURL(/\/(\?.*)?$/)
  await neighbourPhone.page.goto(`/p/${doomed.place}`)
  await expect(neighbourPhone.page.getByText(zh.place.notFound, { exact: true })).toBeVisible()
  // Members have no delete on the place's edit page.
  await neighbourPhone.page.goto(`/p/${created.place}/edit`)
  await expect(neighbourPhone.page.getByRole('heading', { level: 1, name: t.place.title, exact: true })).toBeVisible()
  await expect(neighbourPhone.page.getByRole('button', { name: t.place.delete.action, exact: true })).toHaveCount(0)
})

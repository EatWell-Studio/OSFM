// The core scenarios chained across features (T045), on the shared instance, in the browser: what one feature leaves
// behind is what the next one starts from. The per-feature specs check each feature in depth; this one checks that
// they fit together.
//
//   S2  a member records a place by the shortest path (crosshair, name, attitude, one sentence, save);
//   S3  they record another one from the group chat: the original words as a source, the position as said, "approx";
//   S1  a traveller switches to the city, filters by time slot and "someone says must-try", opens the card from the
//       list, and the navigation links carry the right coordinates (GCJ-02 where the apps expect it);
//   S4  the traveller shares the place; a member opens the link signed out, signs in and is back on the card, the map
//       switched to the place's city and centred on it;
//   a maintainer edits the recorded recommendation and the author finds the notice, which leads to the revisions;
//   three members report a recommendation, it is hidden, the maintainer restores it;
//   S6  the author downloads their personal export and leaves keeping their recommendations; another member leaves
//       deleting theirs; what is left shows "a member who left", and both per-layer exports parse and agree.
//
// The places are in a second made-up city, added for this spec (an archive in the instance's tiles directory and a
// city in the settings) and removed again at its end; it lies in mainland China so that the navigation links convert
// the coordinates. Every step fails on a violation of the content security policy, a request to another origin or an
// uncaught page error (support/browser.ts). Each phone has its own client address (the authentication rate limits).
// Made-up data only.

import { readFile } from 'node:fs/promises'
import { rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, type Page, test } from '@playwright/test'
import type { City, MaintainerInstance, PersonalExport, PlaceCard } from '../src/api/types.gen.ts'
import { wgs84ToGcj02 } from '../src/geo/gcj02.ts'
import { buildArchive, type ArchiveSpec } from './support/archive.ts'
import { attachScreenshots, close, type Person, takeProblems } from './support/browser.ts'
import { zh } from './support/env.ts'
import { makeSessionStale } from './support/session.ts'
import {
  apiAs,
  authenticatorOf,
  createPlace,
  inviteMember,
  newSharedPerson,
  sharedInstance,
  type TestMember,
} from './support/shared.ts'
import type { AuthenticatorApp } from './support/totp.ts'

test.describe.configure({ mode: 'serial' })

/** The second made-up city: a box in mainland China, where the navigation apps expect GCJ-02 (T032). */
const inland = {
  slug: 'test-inland',
  name: 'Test Inland',
  archive: { bbox: [110.4, 33.0, 110.48, 33.06], minZoom: 10, maxZoom: 12 } satisfies ArchiveSpec,
} as const
const [minLon, minLat, maxLon, maxLat] = inland.archive.bbox
const at = (x: number, y: number) => ({ lon: minLon + (maxLon - minLon) * x, lat: minLat + (maxLat - minLat) * y })
const spots = { noodles: at(0.3, 0.4), dumplings: at(0.6, 0.55), tea: at(0.65, 0.5) }

const suffix = Date.now().toString(36)
const names = {
  noodles: `Test Scenario Noodle Stall ${suffix}`,
  dumplings: `Test Scenario Dumpling Cellar ${suffix}`,
  tea: `Test Scenario Tea House ${suffix}`,
}
const texts = {
  noodles: `Test noodles, one sentence ${suffix}`,
  dumplings: `Test dumplings for breakfast ${suffix}`,
  maintainer: `Test dumplings, wording fixed by a maintainer ${suffix}`,
  dee: `Test second opinion on the noodles ${suffix}`,
}
const chat = {
  positionNote: 'Test: opposite the crispy pork stall, down the steps',
  url: 'https://example.org/test-chat/1',
  excerpt: 'Test: the dumpling cellar opposite the crispy pork stall, go before nine',
}

let ann: TestMember // records S2 and S3, later leaves keeping her recommendations
let ben: TestMember // the traveller of S1, shares in S4, reports
let cai: TestMember // opens the shared link signed out, reports
let dee: TestMember // reports, later leaves deleting her recommendations
let caiApp: AuthenticatorApp
const uuids = { noodles: '', noodlesRec: '', dumplings: '', dumplingsRec: '', tea: '', deeRec: '' }
let citiesBefore: City[] = []
let thresholdBefore = 3
const archiveFile = () => join(sharedInstance().dataDir, 'tiles', `${inland.slug}.pmtiles`)

let annPhone: Person
let benPhone: Person
let guestPhone: Person
let deePhone: Person | undefined
let maintainerPhone: Person
const people: Person[] = []

/** The map as the page exposes it to the tests (src/map/places/PlaceLayers.tsx), with what this spec uses of it. */
interface MapLike {
  loaded(): boolean
  isMoving(): boolean
  jumpTo(options: { center: [number, number]; zoom: number }): void
  getCenter(): { lng: number; lat: number }
  getZoom(): number
  once(event: string, listener: () => void): void
}
type HookedWindow = Window & { osfmTestHooks?: { map?: MapLike }; osfmShared?: ShareData[] }

const maintainer = () => sharedInstance().maintainer

test.beforeAll(async ({ browser }) => {
  // The second city: its basemap (the server picks up new archives while it runs) and its entry in the settings.
  writeFileSync(archiveFile(), buildArchive(inland.archive))
  const settings = (await apiAs(maintainer()).get('/instance')) as MaintainerInstance
  citiesBefore = settings.cities
  thresholdBefore = settings.reportThreshold
  const center: [number, number] = [(minLon + maxLon) / 2, (minLat + maxLat) / 2]
  await apiAs(maintainer()).post('/instance', {
    cities: [...citiesBefore, { slug: inland.slug, name: inland.name, bbox: inland.archive.bbox, center }],
    // Three reports hide a recommendation, as the flow says (another spec may have changed it); restored afterwards.
    reportThreshold: 3,
  })

  ann = await inviteMember({ displayName: `Test Scenario Ann ${suffix}` })
  ben = await inviteMember({ displayName: `Test Scenario Ben ${suffix}` })
  cai = await inviteMember({ displayName: `Test Scenario Cai ${suffix}` })
  caiApp = authenticatorOf(cai)
  // A breakfast place nobody says is a must-try: the filters of S1 leave it out.
  const tea = await createPlace(cai, {
    name: names.tea,
    ...spots.tea,
    category: 'cafe',
    recommendation: { attitude: 'good', text: 'Test tea and buns', timeSlots: ['breakfast'] },
  })
  uuids.tea = tea.place

  annPhone = await newSharedPerson(browser, 'scenario-ann', ann)
  benPhone = await newSharedPerson(browser, 'scenario-ben', ben)
  guestPhone = await newSharedPerson(browser, 'scenario-guest')
  maintainerPhone = await newSharedPerson(browser, 'scenario-maintainer', maintainer())
  for (const person of [annPhone, benPhone, guestPhone]) {
    await person.context.addInitScript(() => {
      ;(window as HookedWindow).osfmTestHooks = {}
    })
  }
  // Ben's phone has a share sheet that records what it is given.
  await benPhone.context.addInitScript(() => {
    const w = window as HookedWindow
    w.osfmShared = []
    Object.defineProperty(Navigator.prototype, 'share', {
      configurable: true,
      value: (data: ShareData) => {
        w.osfmShared?.push(data)
        return Promise.resolve()
      },
    })
  })
  people.push(annPhone, benPhone, guestPhone, maintainerPhone)
})

// eslint-disable-next-line no-empty-pattern -- Playwright needs the fixtures argument destructured
test.afterEach(async ({}, testInfo) => {
  await attachScreenshots(people, testInfo)
  expect(takeProblems(people), 'CSP violations, requests to other origins or page errors').toEqual([])
})

// eslint-disable-next-line no-empty-pattern -- as above
test.afterAll(async ({}, testInfo) => {
  // The shared instance as it was: one city, the threshold of before. The places of the second city stay in the
  // database, outside every city, where no map shows them.
  await apiAs(maintainer()).post('/instance', { cities: citiesBefore, reportThreshold: thresholdBefore })
  rmSync(archiveFile(), { force: true })
  await close(people, testInfo.project.outputDir)
})

// ---- helpers ----

function card(page: Page, name: string) {
  return page.getByRole('complementary', { name })
}

function recOnCard(page: Page, rec: string) {
  return page.locator(`#rec-${rec}`)
}

/** Forgets the map the page exposed, before the page shows another one. */
async function forgetMap(page: Page) {
  await page.evaluate(() => {
    const hooks = (window as HookedWindow).osfmTestHooks
    if (hooks) {
      hooks.map = undefined
    }
  })
}

async function mapLoaded(page: Page) {
  await expect(page.locator('canvas.maplibregl-canvas')).toBeVisible()
  await page.waitForFunction(() => (window as HookedWindow).osfmTestHooks?.map?.loaded() === true)
}

/** Moves the map without animation and waits until it has drawn everything. */
async function jumpTo(page: Page, center: { lon: number; lat: number }, zoom: number) {
  await page.evaluate(
    ({ center, zoom }) =>
      new Promise<void>((done) => {
        const map = (window as HookedWindow).osfmTestHooks?.map
        if (!map) {
          throw new Error('no map')
        }
        map.once('idle', done)
        map.jumpTo({ center, zoom })
      }),
    { center: [center.lon, center.lat] as [number, number], zoom },
  )
}

/** The map's centre and zoom while it rests (null while it moves or before it is there). */
function mapView(page: Page): Promise<{ lon: number; lat: number; zoom: number } | null> {
  return page.evaluate(() => {
    const map = (window as HookedWindow).osfmTestHooks?.map
    if (!map?.loaded() || map.isMoving()) {
      return null
    }
    const c = map.getCenter()
    return { lon: c.lng, lat: c.lat, zoom: map.getZoom() }
  })
}

async function offCentre(page: Page, point: { lon: number; lat: number }): Promise<number> {
  const view = await mapView(page)
  return view ? Math.hypot(view.lon - point.lon, view.lat - point.lat) : Infinity
}

function cityChoice(page: Page) {
  return page.getByRole('combobox', { name: zh.map.city })
}

/** Chooses the second city on the map page and waits until the map shows it. */
async function switchToInland(page: Page) {
  await forgetMap(page)
  await cityChoice(page).selectOption(inland.slug)
  await expect(page).toHaveURL(new RegExp(`[?&]city=${inland.slug}(&|$)`))
  await mapLoaded(page)
  await expect
    .poll(async () => {
      const view = await mapView(page)
      return !!view && view.lon > minLon && view.lon < maxLon && view.lat > minLat && view.lat < maxLat
    })
    .toBe(true)
}

/** A choice drawn as a button (a native radio or checkbox inside its label), in the group of that name. */
function choice(page: Page, group: string, label: string) {
  return page.getByRole('group', { name: group }).getByText(label, { exact: true })
}

/** From the map to the form: "+", then "here" with the crosshair where the map was. */
async function newPlaceHere(page: Page, spot: { lon: number; lat: number }) {
  await forgetMap(page)
  await page.getByRole('link', { name: zh.create.newPlace.button }).click()
  await expect(page).toHaveURL(/\/new$/)
  await mapLoaded(page)
  // The crosshair starts where the map was.
  await expect.poll(() => offCentre(page, spot)).toBeLessThan(1e-6)
  await page.getByRole('button', { name: zh.create.pin.next }).click()
  await expect(page.getByRole('heading', { level: 1, name: zh.create.newPlace.title })).toBeVisible()
}

async function placeAs(member: TestMember, place: string): Promise<PlaceCard> {
  return (await apiAs(member).get(`/places/${place}`)) as PlaceCard
}

/** The names of this spec's places in the list, in its order. */
async function listed(page: Page): Promise<string[]> {
  const list = page.getByRole('list', { name: zh.map.list.places })
  await expect(list.or(page.getByText(zh.map.list.empty))).toBeVisible()
  const rows = await list.getByRole('link').allInnerTexts()
  return rows.map((r) => r.split('\n')[0] ?? '').filter((n) => n.startsWith('Test Scenario '))
}

/** The map data of the second city for "someone says must-try", as the member's map asks for it (JSON text). */
async function mustTryPlaces(member: TestMember): Promise<string> {
  return JSON.stringify(await apiAs(member).get(`/places?city=${inland.slug}&mustTry=1`))
}

/** Degrees as the navigation links write them (src/geo/navigation.ts): six decimals, no trailing zeros. */
const degrees = (value: number) => String(Number(value.toFixed(6)))

/** Clicks a download button and returns the parsed file and its name. */
async function download(page: Page, button: ReturnType<Page['getByRole']>): Promise<{ name: string; data: unknown }> {
  const [file] = await Promise.all([page.waitForEvent('download'), button.click()])
  return { name: file.suggestedFilename(), data: JSON.parse(await readFile(await file.path(), 'utf8')) as unknown }
}

interface Collection {
  type: string
  'osfm:schema': string
  features: { id: string; geometry: { type: string; coordinates: number[] }; properties: Record<string, unknown> }[]
}

// ---- the scenarios ----

test('S2: a member records a place by the shortest path', async () => {
  const { page } = annPhone
  await page.goto('/')
  await mapLoaded(page)
  await switchToInland(page)
  await jumpTo(page, spots.noodles, 16)

  await newPlaceHere(page, spots.noodles)
  await page.getByLabel(zh.create.place.name, { exact: true }).fill(names.noodles)
  await choice(page, zh.create.recommendation.attitude, zh.common.attitude.must_try).click()
  await page.getByLabel(zh.create.recommendation.text, { exact: true }).fill(texts.noodles)
  await forgetMap(page)
  await page.getByRole('button', { name: zh.create.newPlace.save, exact: true }).click()

  const shown = card(page, names.noodles)
  await expect(shown.getByRole('heading', { level: 2 })).toHaveText(names.noodles)
  await expect(shown).toContainText(texts.noodles)
  await expect(shown).toContainText(ann.displayName)
  uuids.noodles = /\/p\/([0-9a-f-]{36})/.exec(page.url())?.[1] ?? ''
  expect(uuids.noodles).not.toBe('')
  const saved = await placeAs(ann, uuids.noodles)
  expect(saved.precision).toBe('exact')
  expect(saved.recommendations).toHaveLength(1)
  uuids.noodlesRec = saved.recommendations[0]?.uuid ?? ''
  // The map stays on the second city, centred on the new place.
  await mapLoaded(page)
  await expect.poll(() => offCentre(page, spots.noodles), { timeout: 10_000 }).toBeLessThan(2e-5)
})

test('S3: they record what the group said: the original words as a source, the position as said, approx', async () => {
  const { page } = annPhone
  await jumpTo(page, spots.dumplings, 16)
  await newPlaceHere(page, spots.dumplings)
  const t = zh.create
  await page.getByLabel(t.place.name, { exact: true }).fill(names.dumplings)
  await page.getByRole('button', { name: t.place.details }).click()
  await choice(page, t.place.precision, zh.common.precision.approx).click()
  await page.getByLabel(t.place.positionNote, { exact: true }).fill(chat.positionNote)
  await choice(page, t.recommendation.attitude, zh.common.attitude.must_try).click()
  await page.getByLabel(t.recommendation.text, { exact: true }).fill(texts.dumplings)
  await page.getByRole('button', { name: t.recommendation.more }).click()
  await choice(page, t.recommendation.timeSlots, zh.common.timeSlot.breakfast).click()
  await page.getByRole('button', { name: t.recommendation.addSource }).click()
  const source = page.getByRole('group', { name: t.recommendation.source.replace('{{n}}', '1') })
  await source.getByLabel(t.recommendation.sourceKind, { exact: true }).selectOption('chat')
  await source.getByLabel(t.recommendation.sourceUrl, { exact: true }).fill(chat.url)
  await source.getByLabel(t.recommendation.sourceExcerpt, { exact: true }).fill(chat.excerpt)
  await forgetMap(page)
  await page.getByRole('button', { name: t.newPlace.save, exact: true }).click()

  // The card says the position is approximate (no coordinates), keeps the words as written and shows the source.
  const shown = card(page, names.dumplings)
  await expect(shown.getByRole('heading', { level: 2 })).toHaveText(names.dumplings)
  await expect(shown.getByText(zh.place.approximate, { exact: true })).toBeVisible()
  await expect(shown).toContainText(chat.positionNote)
  const sources = shown.getByRole('list', { name: zh.place.sources })
  await expect(sources).toContainText(zh.common.sourceKind.chat)
  await expect(sources.locator('q')).toHaveText(chat.excerpt)
  const link = sources.getByRole('link')
  await expect(link).toHaveAttribute('href', chat.url)
  await expect(link).toHaveAttribute('rel', 'noopener noreferrer')
  await expect(shown).toContainText(zh.common.timeSlot.breakfast)
  expect(await page.locator('body').innerText()).not.toContain(spots.dumplings.lat.toFixed(4))

  uuids.dumplings = /\/p\/([0-9a-f-]{36})/.exec(page.url())?.[1] ?? ''
  const saved = await placeAs(ann, uuids.dumplings)
  expect(saved).toMatchObject({ precision: 'approx', positionNote: chat.positionNote })
  uuids.dumplingsRec = saved.recommendations[0]?.uuid ?? ''
  expect(saved.recommendations[0]?.sources).toEqual([{ kind: 'chat', url: chat.url, excerpt: chat.excerpt }])
})

test('S1: a traveller switches city, filters by time slot and must-try, and navigates from the card', async () => {
  const { page } = benPhone
  // A phone that has never shown the second city: the map opens on the first one.
  await page.goto('/')
  await mapLoaded(page)
  await expect(cityChoice(page)).not.toHaveValue(inland.slug)
  await switchToInland(page)

  // Breakfast, and someone says must-try.
  await page.getByRole('button', { name: new RegExp(`^${zh.map.filters.button}`) }).click()
  const sheet = page.getByRole('dialog', { name: zh.map.filters.title })
  await sheet
    .getByRole('group', { name: zh.map.filters.slots })
    .getByRole('button', { name: zh.common.timeSlot.breakfast, exact: true })
    .click()
  await sheet.getByRole('checkbox', { name: zh.map.filters.mustTry }).click()
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).toBeHidden()
  await expect(
    page.getByRole('button', { name: zh.map.filters.buttonCount_other.replace('{{count}}', '2') }),
  ).toBeVisible()
  const search = new URL(page.url()).searchParams
  expect(search.get('slots')).toBe('breakfast')
  expect(search.get('mustTry')).toBe('1')

  // The list of the city: the noodles have no time slot, the tea house no must-try; the dumplings have both.
  await page
    .getByRole('navigation', { name: zh.common.nav.label })
    .getByRole('link', { name: zh.common.nav.list, exact: true })
    .click()
  await expect(page).toHaveURL(new RegExp(`/list\\?.*city=${inland.slug}`))
  await expect.poll(() => listed(page)).toEqual([names.dumplings])
  await page
    .getByRole('list', { name: zh.map.list.places })
    .getByRole('link', { name: new RegExp(names.dumplings) })
    .click()
  await expect(page).toHaveURL(new RegExp(`/p/${uuids.dumplings}\\?`))

  // The card: who recommends it and what they said.
  const shown = card(page, names.dumplings)
  await expect(shown.getByRole('heading', { level: 2 })).toHaveText(names.dumplings)
  await expect(recOnCard(page, uuids.dumplingsRec)).toContainText(ann.displayName)
  await expect(recOnCard(page, uuids.dumplingsRec)).toContainText(zh.common.attitude.must_try)
  await expect(shown.getByLabel(zh.place.counts)).toHaveText(`${zh.common.attitude.must_try} 1`)

  // Navigation: in mainland China Amap and Google get GCJ-02, Apple WGS-84 (T032), from the place's stored position.
  const { lat, lon } = await placeAs(ben, uuids.dumplings)
  const gcj = wgs84ToGcj02({ lat, lon })
  const shiftMetres = Math.hypot((gcj.lon - lon) * Math.cos((lat * Math.PI) / 180), gcj.lat - lat) * 111_320
  expect(shiftMetres).toBeGreaterThan(100)
  expect(shiftMetres).toBeLessThan(1000)
  const name = encodeURIComponent(names.dumplings)
  const apps = shown.getByRole('group', { name: zh.share.navigate }).getByRole('link')
  await expect(apps).toHaveCount(3)
  await expect(apps.nth(0)).toHaveAttribute(
    'href',
    `https://uri.amap.com/marker?position=${degrees(gcj.lon)},${degrees(gcj.lat)}&name=${name}&coordinate=gaode&callnative=1`,
  )
  await expect(apps.nth(1)).toHaveAttribute(
    'href',
    `https://maps.apple.com/?ll=${degrees(lat)},${degrees(lon)}&q=${name}`,
  )
  await expect(apps.nth(2)).toHaveAttribute(
    'href',
    `https://www.google.com/maps/search/?api=1&query=${degrees(gcj.lat)}%2C${degrees(gcj.lon)}`,
  )
  // The stored position is the one recorded through the crosshair (rounded by the server).
  expect(Math.abs(lat - spots.dumplings.lat)).toBeLessThan(1e-5)
  expect(Math.abs(lon - spots.dumplings.lon)).toBeLessThan(1e-5)
})

test('S4: the place is shared; the link opened signed out leads to the card after sign-in', async () => {
  const { page } = benPhone
  await card(page, names.dumplings).getByRole('button', { name: zh.share.sharePlace }).click()
  await expect.poll(() => page.evaluate(() => (window as HookedWindow).osfmShared?.length)).toBe(1)
  const shared = await page.evaluate(() => (window as HookedWindow).osfmShared?.[0])
  const lines = (shared?.text ?? '').split('\n')
  expect(lines[0]).toContain(
    zh.share.text.placeWithCity.replace('{{name}}', names.dumplings).replace('{{city}}', inland.name),
  )
  const link = lines.at(-1) ?? ''
  expect(link).toBe(`${sharedInstance().baseURL}/p/${uuids.dumplings}`)

  // Cai opens it on a phone that is not signed in (and has never shown the second city).
  const guest = guestPhone.page
  await guest.goto(link)
  await expect(guest).toHaveURL(`${sharedInstance().baseURL}/login?next=${encodeURIComponent(`/p/${uuids.dumplings}`)}`)
  const form = zh.auth.login.password
  await guest.getByLabel(form.loginName, { exact: true }).fill(cai.loginName)
  await guest.getByLabel(form.password, { exact: true }).fill(cai.password)
  await guest.getByRole('button', { name: form.next, exact: true }).click()
  await guest.getByLabel(form.totp, { exact: true }).fill(await caiApp.code())
  await guest.getByRole('button', { name: form.signIn, exact: true }).click()

  // Back on the card; the map switched to the place's city and centres the place.
  await expect(guest).toHaveURL(new RegExp(`/p/${uuids.dumplings}\\?city=${inland.slug}$`))
  await expect(card(guest, names.dumplings).getByRole('heading', { level: 2 })).toHaveText(names.dumplings)
  await expect(cityChoice(guest)).toHaveValue(inland.slug)
  await mapLoaded(guest)
  await expect.poll(() => offCentre(guest, spots.dumplings), { timeout: 10_000 }).toBeLessThan(1e-4)
  expect((await mapView(guest))?.zoom).toBeGreaterThanOrEqual(15)
})

test('a maintainer edits the recommendation; the author finds the notice and the revisions', async () => {
  const { page } = maintainerPhone
  await page.goto(`/p/${uuids.dumplings}`)
  await recOnCard(page, uuids.dumplingsRec).getByRole('link', { name: zh.edit.card.edit, exact: true }).click()
  await expect(page.getByText(zh.edit.recommendation.asMaintainer, { exact: true })).toBeVisible()
  const field = page.getByLabel(zh.create.recommendation.text, { exact: true })
  await expect(field).toHaveValue(texts.dumplings)
  await field.fill(texts.maintainer)
  await page.getByRole('button', { name: zh.edit.recommendation.save, exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/p/${uuids.dumplings}(\\?|$)`))
  const marker = new RegExp(`^${zh.place.editedByMaintainer.split(' {{')[0] ?? ''}`)
  await expect(recOnCard(page, uuids.dumplingsRec).getByRole('link', { name: marker })).toBeVisible()
  // What S3 recorded besides the text is unchanged.
  await expect(recOnCard(page, uuids.dumplingsRec).locator('q')).toHaveText(chat.excerpt)

  // Ann: an unread notice on "me", which leads to the revisions.
  const author = annPhone.page
  await author.goto('/')
  const me = author
    .getByRole('navigation', { name: zh.common.nav.label })
    .getByRole('link', { name: new RegExp(zh.common.nav.me) })
  await expect(me).toContainText(zh.notices.unreadBadge_one.replace('{{count}}', '1'))
  await me.click()
  await author
    .getByRole('link', { name: zh.notices.kind.maintainer_edited.target.replace('{{place}}', names.dumplings) })
    .click()
  await expect(author).toHaveURL(new RegExp(`/r/${uuids.dumplingsRec}/history$`))
  await expect(author.getByRole('heading', { level: 1, name: zh.edit.history.title, exact: true })).toBeVisible()
  const main = author.getByRole('main')
  await expect(main).toContainText(texts.maintainer)
  await expect(main).toContainText(texts.dumplings)
  await expect(main).toContainText(zh.edit.history.byMaintainer.split(' {{')[0] ?? '')
  await expect(main).not.toContainText(maintainer().displayName)
})

test('three members report a recommendation: it is hidden, the maintainer restores it', async ({ browser }) => {
  // Dee joins and adds her opinion of the noodles: the place stays on the map while Ann's is hidden.
  dee = await inviteMember({ displayName: `Test Scenario Dee ${suffix}` })
  uuids.deeRec = (
    (await apiAs(dee).post(`/places/${uuids.noodles}/recommendations`, { attitude: 'ok', text: texts.dee })) as {
      recommendation: string
    }
  ).recommendation
  deePhone = await newSharedPerson(browser, 'scenario-dee', dee)
  people.push(deePhone)

  const t = zh.reports
  const reporters = [benPhone, guestPhone, deePhone]
  for (const [i, { page }] of reporters.entries()) {
    await page.goto(`/p/${uuids.noodles}`)
    const rec = recOnCard(page, uuids.noodlesRec)
    await expect(rec).toContainText(texts.noodles)
    await rec.getByRole('button', { name: t.report.action, exact: true }).click()
    const form = rec.getByRole('form', { name: t.report.title })
    await form.getByRole('radio', { name: t.reason.false_or_duplicate, exact: true }).check()
    await form.getByRole('button', { name: t.report.submit, exact: true }).click()
    if (i < reporters.length - 1) {
      await expect(rec.getByText(t.report.done, { exact: true })).toBeVisible()
    } else {
      // The third report hides it: gone from the reporter's card, the place stays with Dee's recommendation.
      await expect(rec).toHaveCount(0)
      await expect(card(page, names.noodles).getByLabel(zh.place.counts)).toHaveText(`${zh.common.attitude.ok} 1`)
    }
  }
  // The map data no longer finds the noodles by "must-try" (only Dee's "ok" is left there).
  expect(await mustTryPlaces(ben)).not.toContain(names.noodles)

  // Ann sees it hidden, and why.
  await annPhone.page.goto(`/p/${uuids.noodles}`)
  const hidden = recOnCard(annPhone.page, uuids.noodlesRec)
  await expect(hidden.getByText(zh.place.hidden, { exact: true })).toBeVisible()
  await expect(hidden).toContainText(zh.place.hiddenKind.reports)

  // The maintainer restores it from the review.
  const review = maintainerPhone.page
  await review.goto('/admin/reports')
  const item = review
    .getByRole('list', { name: t.queue.label, exact: true })
    .getByRole('listitem', { name: names.noodles, exact: true })
  await expect(item.getByText(t.queue.openReports_other.replace('{{count}}', '3'), { exact: true })).toBeVisible()
  for (const reporter of [ben, cai, dee]) {
    await expect(review.locator('main')).not.toContainText(reporter.displayName)
  }
  await item.getByRole('button', { name: t.queue.restore, exact: true }).click()
  await expect(review.getByText(t.queue.done.restored, { exact: true })).toBeVisible()

  // Back for everyone; Ann has a notice for each turn.
  expect(await mustTryPlaces(ben)).toContain(names.noodles)
  await benPhone.page.goto(`/p/${uuids.noodles}`)
  await expect(recOnCard(benPhone.page, uuids.noodlesRec)).toContainText(texts.noodles)
  await annPhone.page.goto('/me')
  for (const kind of ['hidden_by_reports', 'restored'] as const) {
    await expect(
      annPhone.page.getByRole('link', { name: zh.notices.kind[kind].target.replace('{{place}}', names.noodles) }),
    ).toBeVisible()
  }
})

test('S6: the author exports her data and leaves keeping her recommendations', async () => {
  const { page, context } = annPhone
  await page.goto('/me')
  const section = page.getByRole('region', { name: zh.leave.title, exact: true })

  // The export the leave section offers first: everything she recorded, as the scenarios left it.
  const exported = await download(page, section.getByRole('button', { name: zh.leave.export, exact: true }))
  const { name } = exported
  const data = exported.data as PersonalExport
  expect(name).toMatch(/^osfm-personal-export-\d{4}-\d{2}-\d{2}\.json$/)
  expect(data['osfm:schema']).toBe('osfm-personal/1')
  expect(data.account).toMatchObject({ uuid: ann.uuid, displayName: ann.displayName })
  const recs = new Map(data.recommendations.map((r) => [r.uuid, r]))
  expect([...recs.keys()].sort()).toEqual([uuids.noodlesRec, uuids.dumplingsRec].sort())
  expect(recs.get(uuids.noodlesRec)).toMatchObject({ text: texts.noodles, attitude: 'must_try' })
  expect(recs.get(uuids.noodlesRec)?.hidden ?? null).toBeNull()
  const dumplings = recs.get(uuids.dumplingsRec)
  expect(dumplings).toMatchObject({ text: texts.maintainer, timeSlots: ['breakfast'] })
  expect(dumplings?.sources).toEqual([{ kind: 'chat', url: chat.url, excerpt: chat.excerpt }])
  expect(dumplings?.place).toMatchObject({ uuid: uuids.dumplings, name: names.dumplings })
  expect(dumplings?.revisions.map((r) => [r.editorRole, r.content.text])).toEqual([['maintainer', texts.dumplings]])
  expect(data.notices.map((n) => n.kind).sort()).toEqual(['hidden_by_reports', 'maintainer_edited', 'restored'])
  const raw = JSON.stringify(data)
  // Of the other people only the inviter's name, by design; not who edited, reported or recommended alongside.
  expect(data.account.invitedBy).toBe(maintainer().displayName)
  expect(raw).not.toContain(maintainer().uuid)
  for (const other of [ben, cai, dee]) {
    expect(raw).not.toContain(other.uuid)
    expect(raw).not.toContain(other.displayName)
  }

  // Ten minutes after the last verification: leaving asks for one first.
  await makeSessionStale(context, sharedInstance().dataDir)
  await page.reload()
  await section.getByRole('radio', { name: new RegExp(`^${zh.leave.keep}`) }).check()
  await section.getByRole('button', { name: zh.leave.start, exact: true }).click()
  await section.getByRole('button', { name: zh.leave.confirm, exact: true }).click()
  const panel = page.getByRole('region', { name: zh.auth.credentials.verify.title })
  await expect(panel).toBeVisible()
  await panel.getByLabel(zh.auth.login.password.password, { exact: true }).fill(ann.password)
  await panel.getByLabel(zh.auth.credentials.verify.code, { exact: true }).fill(await authenticatorOf(ann).code())
  await panel.getByRole('button', { name: zh.auth.credentials.verify.submit, exact: true }).click()
  await expect(page).toHaveURL(/\/login$/)
  await expect(page.getByText(zh.leave.done, { exact: true })).toBeVisible()
  await expect(apiAs(ann).get('/me')).rejects.toMatchObject({ status: 401 })
})

test('S6: another member leaves deleting her recommendations', async () => {
  if (!deePhone) {
    throw new Error('no phone for Dee')
  }
  const { page } = deePhone
  await page.goto('/me')
  const section = page.getByRole('region', { name: zh.leave.title, exact: true })
  await section.getByRole('radio', { name: new RegExp(`^${zh.leave.delete}`) }).check()
  await section.getByRole('button', { name: zh.leave.start, exact: true }).click()
  // Registered a few minutes ago: no re-verification needed.
  await section.getByRole('button', { name: zh.leave.confirm, exact: true }).click()
  await expect(page).toHaveURL(/\/login$/)
  await expect(page.getByText(zh.leave.done, { exact: true })).toBeVisible()
  await expect(apiAs(dee).get('/me')).rejects.toMatchObject({ status: 401 })
})

test('what is left: kept recommendations by a member who left, nothing of the deleted ones, and both layers', async () => {
  const { page } = benPhone
  // The noodles: Ann's kept as by a member who left, Dee's gone.
  await page.goto(`/p/${uuids.noodles}`)
  const noodles = card(page, names.noodles)
  await expect(noodles.getByRole('heading', { level: 2 })).toHaveText(names.noodles)
  await expect(recOnCard(page, uuids.noodlesRec)).toContainText(zh.place.authorLeft)
  await expect(recOnCard(page, uuids.noodlesRec)).toContainText(texts.noodles)
  await expect(recOnCard(page, uuids.deeRec)).toHaveCount(0)
  await expect(noodles.getByLabel(zh.place.counts)).toHaveText(`${zh.common.attitude.must_try} 1`)
  await expect(page.locator('body')).not.toContainText(ann.displayName)
  // The dumplings keep the maintainer's edit.
  await page.goto(`/p/${uuids.dumplings}`)
  const rec = recOnCard(page, uuids.dumplingsRec)
  await expect(rec).toContainText(zh.place.authorLeft)
  await expect(rec).toContainText(texts.maintainer)

  // Both layers, from "me": GeoJSON with the places of the scenarios and what is left of the recommendations.
  await page.goto('/me')
  const section = page.getByRole('region', { name: zh.layerExport.title })
  const places = (await download(page, section.getByRole('button', { name: zh.layerExport.places.download }))) as {
    data: Collection
  }
  expect(places.data).toMatchObject({ type: 'FeatureCollection', 'osfm:schema': 'osfm-places/1' })
  const placeById = new Map(places.data.features.map((f) => [f.id, f]))
  for (const uuid of [uuids.noodles, uuids.dumplings, uuids.tea]) {
    expect(placeById.get(uuid)?.geometry.type).toBe('Point')
  }
  const dumplingsPoint = placeById.get(uuids.dumplings)
  expect(dumplingsPoint?.properties['osfm:precision']).toBe('approx')
  expect(dumplingsPoint?.properties['osfm:position_note']).toBe(chat.positionNote)
  expect(dumplingsPoint?.geometry.coordinates[0]).toBeCloseTo(spots.dumplings.lon, 4)
  expect(dumplingsPoint?.geometry.coordinates[1]).toBeCloseTo(spots.dumplings.lat, 4)

  const recs = (await download(
    page,
    section.getByRole('button', { name: zh.layerExport.recommendations.download }),
  )) as {
    data: Collection
  }
  expect(recs.data).toMatchObject({ type: 'FeatureCollection', 'osfm:schema': 'osfm-recommendations/1' })
  const recById = new Map(recs.data.features.map((f) => [f.id, f.properties]))
  expect(recById.get(uuids.noodlesRec)).toMatchObject({
    'osfm:place': uuids.noodles,
    'osfm:display_name': zh.place.authorLeft,
  })
  expect(recById.get(uuids.dumplingsRec)).toMatchObject({
    'osfm:place': uuids.dumplings,
    'osfm:display_name': zh.place.authorLeft,
  })
  expect(recById.get(uuids.dumplingsRec)?.['osfm:edited_by_maintainer_at']).toBeTruthy()
  expect(recById.has(uuids.deeRec)).toBe(false)
  const raw = JSON.stringify([places.data, recs.data])
  for (const gone of [texts.dee, ann.displayName, ann.uuid, dee.displayName, dee.uuid]) {
    expect(raw).not.toContain(gone)
  }
})

import { expect, test, type Page } from '@playwright/test'
import { signIn } from './helpers.js'
import { FakeBridge, forgetAppRead, LUKAS } from './store.js'

const bridge = new FakeBridge()
test.afterEach(() => {
  bridge.cleanup()
  forgetAppRead(LUKAS)
})

/** Every photo is a flat colour, a different one per message. */
async function fakePhotos(page: Page) {
  await page.route('**/api/media/**', (route) => {
    const hue = [...route.request().url()].reduce((n, c) => (n * 31 + c.charCodeAt(0)) % 360, 7)
    return route.fulfill({
      contentType: 'image/svg+xml',
      body: `<svg xmlns="http://www.w3.org/2000/svg" width="400" height="300"><rect width="400" height="300" fill="hsl(${hue} 40% 45%)"/></svg>`,
    })
  })
}

test('photos sent together are one grid, and the viewer goes through all of them', async ({ page }) => {
  await fakePhotos(page)
  await signIn(page)
  bridge.insertPhotos(LUKAS, 'ALBUM', 6)
  await page.locator('.row .name', { hasText: 'Lukas Brenner' }).click()
  const album = page.getByRole('group', { name: '6 photos' })
  await expect(album).toBeVisible()
  await expect(album.getByRole('button')).toHaveCount(4)
  await expect(album.locator('.tile-more')).toHaveText('+2')
  const boxes = await Promise.all((await album.locator('.tile').all()).map((t) => t.boundingBox()))
  expect(boxes[0]?.y).toBe(boxes[1]?.y)
  expect(boxes[2]?.y).toBeGreaterThan(boxes[0]!.y)

  await album.getByRole('button', { name: 'Open photo 4 of 6' }).click()
  await expect(page.getByRole('dialog', { name: 'Photo 4 of 6' })).toBeVisible()
  await page.keyboard.press('ArrowRight')
  await page.getByRole('button', { name: 'Next photo' }).click()
  await expect(page.getByRole('dialog', { name: 'Photo 6 of 6' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Next photo' })).toHaveCount(0)
  // The menu is that photo's own, also for one behind the "+2".
  await page.getByRole('button', { name: 'Message options' }).last().click()
  await expect(page.getByRole('dialog', { name: 'Message actions' })).toBeVisible()
  await expect(page.locator('.viewer')).toHaveCount(0)
  await page.keyboard.press('Escape')
})

test('channels have their own tab, and the tab stays while one is open', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await signIn(page)
  await expect(page.locator('.row').first()).toBeVisible()
  await expect(page.locator('.row .name', { hasText: 'Lučka uprava' })).toHaveCount(0)
  await page.getByRole('link', { name: 'Channels' }).click()
  await page.locator('.row .name', { hasText: 'Lučka uprava' }).click()
  await expect(page.locator('.msg').first()).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Channels' })).toBeVisible()
  await expect(page.locator('.tab[aria-current=page]')).toHaveText('Channels')
  await expect(page.getByText("Only the channel's admins can post here.")).toBeVisible()
  await expect(page.locator('.composer')).toHaveCount(0)
})

test('on a phone, back from a channel returns to the channels', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 700 })
  await signIn(page)
  await page.getByRole('link', { name: 'Channels' }).click()
  await page.locator('.row .name', { hasText: 'Lučka uprava' }).click()
  await page.getByRole('link', { name: 'Back to chats' }).click()
  await expect(page.getByRole('heading', { name: 'Channels' })).toBeVisible()
  // Five tabs fit without cutting a label.
  const cut = await page.evaluate<number>(
    `[...document.querySelectorAll('.tab span')].filter((e) => e.scrollWidth > e.clientWidth).length`,
  )
  expect(cut).toBe(0)
})

test('the header has a search button', async ({ page }) => {
  await signIn(page)
  await page.locator('.row .name', { hasText: 'Ekipa za vikend' }).click()
  await page.getByRole('button', { name: 'Search in chat' }).click()
  await expect(page.locator('.chatpane input[type=search]')).toBeFocused()
})

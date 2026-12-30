import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { signIn } from './helpers.js'
import { FakeBridge } from './store.js'

let restore = () => {}
test.afterEach(() => {
  restore()
  restore = () => {}
})

const bubble = (page: Page) => page.locator('.msg.me .bubble:not(.deleted)').first()
const fill = (page: Page) => bubble(page).evaluate((e) => getComputedStyle(e).backgroundColor)
const back = (page: Page) => page.locator('.msgs').evaluate((e) => getComputedStyle(e).backgroundImage)

test('message colour and background are picked in Settings and survive a reload', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'dark' })
  await signIn(page)
  const open = () => page.locator('.row .name', { hasText: 'Ekipa za vikend' }).click()
  await open()
  expect(await fill(page)).toBe('rgb(29, 56, 80)')
  expect(await back(page)).toContain('url(')
  await page.getByRole('link', { name: 'Back to chats' }).click()

  await page.getByRole('link', { name: 'Settings' }).click()
  await expect(page.getByRole('radio', { name: 'Blue' })).toBeChecked()
  await expect(page.getByRole('radio', { name: 'Waves' })).toBeChecked()
  // Every sample shows its own colour, whatever is chosen.
  const samples = () => page.locator('.look-bubble').evaluateAll((all) => all.map((e) => getComputedStyle(e).backgroundColor))
  const before = await samples()
  expect(new Set(before).size).toBe(4)
  await page.getByRole('radio', { name: 'Amber' }).check()
  await page.getByRole('radio', { name: 'Plain' }).check()
  expect(await samples()).toEqual(before)

  await page.goto('/')
  await expect(page.locator('html')).toHaveAttribute('data-me', 'amber')
  await open()
  expect(await fill(page)).toBe('rgb(240, 169, 74)')
  expect(await back(page)).toBe('none')
})

for (const theme of ['dark', 'light'] as const) {
  test(`${theme}: every message colour is readable`, async ({ page }) => {
    test.setTimeout(90_000)
    await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' })
    restore = new FakeBridge().allMine('Ekipa za vikend') // quotes, voice notes, polls, files: all in my colour
    await page.setViewportSize({ width: 390, height: 3000 })
    await signIn(page)
    await page.locator('.row .name', { hasText: 'Ekipa za vikend' }).click() // every message kind
    await expect(bubble(page)).toBeVisible()
    // Over a pattern the checker cannot tell what is behind text without a bubble, and says nothing.
    await page.evaluate(() => void (document.documentElement.dataset.back = 'plain'))
    for (const colour of ['blue', 'grey', 'amber', 'brown']) {
      await page.evaluate((c) => void (document.documentElement.dataset.me = c), colour)
      await page.evaluate(() => Promise.all(document.getAnimations().map((a) => a.finished.catch(() => undefined))))
      const { violations } = await new AxeBuilder({ page }).withRules(['color-contrast']).analyze()
      expect.soft(violations.flatMap((v) => v.nodes.map((n) => `${n.target.join(' ')} | ${n.any[0]?.message}`)), colour).toEqual([])
    }
  })
}

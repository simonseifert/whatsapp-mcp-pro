import { expect, test } from '@playwright/test'
import { signIn } from './helpers.js'
import { FakeBridge, forgetAppRead, stub } from './store.js'

const ANA = '385910000001@s.whatsapp.net'
const NIKOLA = '385910000006@s.whatsapp.net'
let bridge: FakeBridge
test.beforeEach(() => {
  bridge = new FakeBridge()
})
test.afterEach(() => {
  bridge.cleanup()
  forgetAppRead(ANA)
  forgetAppRead(NIKOLA)
})

test('opening an unread chat marks it read: the badge goes and stays gone', async ({ page }) => {
  await signIn(page)
  await expect(page.getByLabel('2 unread', { exact: true })).toBeVisible()
  const read = page.waitForResponse((r) => r.url().includes('/read') && r.request().method() === 'POST')
  await page.locator('.row .name', { hasText: 'Ana Kovačević' }).click()
  expect((await read).ok()).toBe(true)
  await page.goto('/')
  await expect(page.getByRole('heading', { name: 'Chats' })).toBeVisible()
  await expect(page.locator('.row', { hasText: 'Ana Kovačević' }).locator('.badge')).toHaveCount(0)
  await expect(page.getByLabel('2 unread', { exact: true })).toHaveCount(0)
})

test('a message arriving in the open, visible chat is marked read too', async ({ page }) => {
  await signIn(page)
  await page.locator('.row .name', { hasText: 'Ana Kovačević' }).click()
  await expect(page.locator('.msg').first()).toBeVisible()
  const read = page.waitForResponse((r) => r.url().includes('/read') && r.request().method() === 'POST')
  bridge.insert(ANA, 'LIVE-R', 'Stigla sam')
  await expect(page.locator('.msg', { hasText: 'Stigla sam' })).toBeVisible({ timeout: 3000 })
  expect((await read).ok()).toBe(true)
})

test('opening a chat the phone marked unread clears its dot', async ({ page }) => {
  await signIn(page)
  const row = page.locator('.row', { hasText: 'Nikola' })
  await expect(row.locator('.dot')).toBeVisible()
  const read = page.waitForResponse((r) => r.url().includes('/read') && r.request().method() === 'POST')
  await row.locator('.name').click()
  await expect(page.locator('.msg').first()).toBeVisible()
  expect((await read).ok()).toBe(true) // leaving earlier would cancel it
  await page.goto('/')
  await expect(page.getByRole('heading', { name: 'Chats' })).toBeVisible()
  await expect(page.locator('.row', { hasText: 'Nikola' }).locator('.dot')).toHaveCount(0)
})

test('with blue ticks off in Settings, opening a chat sends only the quiet receipt', async ({ page }) => {
  await stub.reset()
  await signIn(page)
  await page.getByRole('link', { name: 'Settings' }).first().click()
  const toggle = page.getByRole('switch', { name: 'Read without blue ticks' })
  await expect(toggle).toBeEnabled()
  await expect(toggle).not.toBeChecked()
  await toggle.click()
  await expect(toggle).toBeChecked()
  await toggle.scrollIntoViewIfNeeded()
  await page.screenshot({ path: test.info().outputPath('settings.png') })
  try {
    await page.goto('/')
    await page.locator('.row .name', { hasText: 'Ana Kovačević' }).click()
    const reads = async () => (await stub.log()).filter((c) => c.path === '/api/read').map((c) => c.receipt_type)
    await expect.poll(reads).toEqual(['read-self'])
  } finally {
    await page.request.put('/api/reading', { data: { quiet: false }, headers: { Origin: new URL(page.url()).origin } })
  }
  await page.goto('/settings')
  await expect(toggle).toBeEnabled()
  await expect(toggle).not.toBeChecked()
})

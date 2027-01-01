import { expect, test, type Page } from '@playwright/test'
import { signIn } from './helpers.js'
import { forgetAppRead, stub } from './store.js'

const ANA = '385910000001@s.whatsapp.net'

test.beforeEach(async () => {
  await stub.reset()
})
test.afterEach(async () => {
  await stub.reset()
  stub.cleanup()
  forgetAppRead(ANA)
})

const sends = async () => (await stub.log()).filter((c) => c.path === '/api/send')

/** Switches Undo send on in Settings, then opens Ana's chat. */
async function openAna(page: Page) {
  await signIn(page)
  await page.getByRole('link', { name: 'Settings' }).first().click()
  const toggle = page.getByRole('switch', { name: 'Undo send' })
  await expect(toggle).not.toBeChecked()
  await toggle.click()
  await expect(toggle).toBeChecked()
  await page.goto(`/chat/${encodeURIComponent(ANA)}`)
  await expect(page.locator('.msg').first()).toBeVisible()
}

test('undo puts the text and its reply back in front of what was typed since, and nothing is sent', async ({ page }) => {
  await openAna(page)
  const target = page.locator('.msg.them', { hasText: 'Ja sam slobodna u 7' })
  await target.hover()
  await target.getByRole('button', { name: 'Reply' }).click()
  const box = page.getByRole('textbox', { name: 'Message' })
  await box.fill('Krivi tekst')
  await box.press('Enter')
  const bubble = page.locator('.msg.me', { hasText: 'Krivi tekst' })
  await expect(bubble).toHaveClass(/held/)
  const undo = page.getByRole('button', { name: 'Undo send' })
  await expect(undo).toBeInViewport({ ratio: 1 })
  await page.screenshot({ path: test.info().outputPath('held.png') })
  await box.fill('dalje')
  await undo.click()
  await expect(bubble).toHaveCount(0)
  await expect(box).toHaveValue('Krivi tekst\ndalje')
  await expect(box).toBeFocused()
  await expect(page.locator('.replybar')).toContainText('Ja sam slobodna u 7')
  await page.waitForTimeout(6000)
  expect(await sends()).toHaveLength(0)
})

test('without an undo the message goes out once after the wait', async ({ page }) => {
  await openAna(page)
  const box = page.getByRole('textbox', { name: 'Message' })
  await box.fill('Ipak ide')
  await box.press('Enter')
  await page.waitForTimeout(2500)
  expect(await sends()).toHaveLength(0)
  const bubble = page.locator('.msg.me', { hasText: 'Ipak ide' })
  await expect(bubble.locator('.meta time')).toBeVisible({ timeout: 8000 })
  await expect(page.getByRole('button', { name: 'Undo send' })).toHaveCount(0)
  await expect(bubble).toHaveCount(1)
  expect(await sends()).toHaveLength(1)
})

test('leaving the page sends what is waiting', async ({ page }) => {
  await openAna(page)
  const box = page.getByRole('textbox', { name: 'Message' })
  await box.fill('Zatvaram')
  await box.press('Enter')
  await expect(page.locator('.msg.held')).toHaveCount(1)
  await page.goto('about:blank')
  await expect.poll(async () => (await sends()).map((c) => c.message), { timeout: 3000 }).toEqual(['Zatvaram'])
})

test('undo on a file opens it again with its caption', async ({ page }) => {
  await openAna(page)
  await page.getByTestId('file-input').setInputFiles({ name: 'racun.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.4 x') })
  const sheet = page.getByRole('dialog', { name: 'Send a file' })
  await sheet.getByLabel('Caption').fill('Evo računa')
  await sheet.getByRole('button', { name: 'Send' }).click()
  await expect(page.locator('.msg.held')).toHaveCount(1)
  await page.getByRole('button', { name: 'Undo send' }).click()
  await expect(sheet.getByLabel('Caption')).toHaveValue('Evo računa')
  await expect(sheet).toContainText('racun.pdf')
  await expect(page.locator('.msg.held')).toHaveCount(0)
})

test('closing the page on a waiting file asks first, and the file goes out', async ({ page }) => {
  await openAna(page)
  await page.getByTestId('file-input').setInputFiles({ name: 'racun.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.4 x') })
  await page.getByRole('dialog', { name: 'Send a file' }).getByRole('button', { name: 'Send' }).click()
  await expect(page.locator('.msg.held')).toHaveCount(1)
  const asked = page.waitForEvent('dialog')
  await page.close({ runBeforeUnload: true })
  const dialog = await asked
  expect(dialog.type()).toBe('beforeunload')
  await dialog.dismiss()
  await expect(page.locator('.msg.held')).toHaveCount(0, { timeout: 3000 })
  await expect.poll(async () => (await sends()).map((c) => 'media_path' in c)).toEqual([true])
})

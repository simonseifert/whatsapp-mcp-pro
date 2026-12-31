import { expect, test } from '@playwright/test'
import { signIn } from './helpers.js'
import { FakeBridge, LUKAS } from './store.js'

test('to reply: a new message puts a chat there, "No reply needed" takes it out', async ({ page }) => {
  const bridge = new FakeBridge()
  try {
    await signIn(page)
    bridge.insert(LUKAS, 'waits', 'Kommst du morgen?')
    await page.getByRole('button', { name: 'To reply' }).click()
    const row = page.locator('.row', { hasText: 'Kommst du morgen?' })
    await expect(row).toBeVisible()
    await page.screenshot({ path: test.info().outputPath('to-reply.png') })
    await row.click({ button: 'right' })
    await page.getByRole('button', { name: 'No reply needed' }).click()
    await expect(row).toHaveCount(0)
  } finally {
    bridge.cleanup()
  }
})

test('set a reminder on a message, find it above the chats, remove it', async ({ page }) => {
  await signIn(page)
  await page.locator('.row .name', { hasText: 'Ekipa za vikend' }).click()
  await expect(page.locator('.msg').last()).toBeVisible()
  await page.getByRole('button', { name: 'Message options' }).first().focus()
  await page.keyboard.press('Enter')
  await page.getByRole('button', { name: 'Remind me' }).click()
  const sheet = page.getByRole('dialog', { name: 'Remind me' })
  await expect(sheet.getByText(/Notifications are off/)).toBeVisible()
  await page.screenshot({ path: test.info().outputPath('sheet.png') })
  await sheet.getByRole('button', { name: /^Tomorrow morning/ }).click()
  await expect(sheet).toHaveCount(0)

  await page.goto('/')
  await page.getByRole('link', { name: /^Reminders/ }).click()
  await expect(page.getByRole('heading', { name: 'Reminders' })).toBeVisible()
  const row = page.locator('.remind-row', { hasText: 'Ekipa za vikend' })
  await expect(row.getByText('Tomorrow 09:00')).toBeVisible()
  await page.screenshot({ path: test.info().outputPath('reminders.png') })
  await row.getByRole('button', { name: /^Remove reminder/ }).click()
  await expect(page.getByText(/^No reminders\./)).toBeVisible()
})

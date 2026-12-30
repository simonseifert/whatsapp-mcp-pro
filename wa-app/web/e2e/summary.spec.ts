import { expect, test } from '@playwright/test'
import { signIn } from './helpers.js'

test('catch me up: choose, read the points, jump to a message', async ({ page }) => {
  await signIn(page)
  await page.locator('.row .name', { hasText: 'Marta Dugi' }).click()
  await expect(page.locator('.msg').last()).toBeVisible()
  const target = await page.locator('.msg').nth(5).getAttribute('data-message-id')
  await page.route('**/api/chats/*/summary', (route) =>
    route.fulfill({
      json: {
        points: [
          { text: 'Marta pita možeš li u subotu donijeti ključeve od vikendice.', message_id: target, for_me: true },
          { text: 'Dogovoren je polazak u 9:00 ispred kolodvora.', message_id: null, for_me: false },
        ],
        messages: 50,
        since_iso: new Date(Date.now() - 86_400_000).toISOString(),
      },
    }),
  )
  await page.getByRole('button', { name: 'Chat menu' }).click()
  await page.getByRole('button', { name: 'Catch me up' }).click()
  const sheet = page.getByRole('dialog', { name: 'Catch me up' })
  await page.screenshot({ path: test.info().outputPath('choose.png') })
  await sheet.getByRole('button', { name: 'Last 50 messages' }).click()
  const point = sheet.getByRole('button', { name: /Waiting for you/ })
  expect((await point.boundingBox())?.height).toBeGreaterThanOrEqual(44)
  await page.screenshot({ path: test.info().outputPath('points.png') })
  await point.click()
  await expect(sheet).toHaveCount(0)
  await expect(page.locator(`[data-message-id="${target}"]`)).toBeInViewport()
})

import { expect, test } from '@playwright/test'
import { signIn } from './helpers.js'

test('vote on a poll, then create one', async ({ page }) => {
  await signIn(page)
  await page.locator('.row .name', { hasText: 'Ekipa za vikend' }).click()
  const poll = page.locator('.msg', { hasText: 'Ručak poslije?' })
  const mate = poll.getByRole('button', { name: /^Konoba kod Mate/ })
  await expect(poll.getByRole('button', { name: /^Nosimo sendviče, 1 vote/ })).toHaveAttribute('aria-pressed', 'true')
  expect((await mate.boundingBox())?.height).toBeGreaterThanOrEqual(44)
  await mate.click()
  await expect(poll.getByRole('button', { name: 'Konoba kod Mate, 4 votes' })).toHaveAttribute('aria-pressed', 'true')
  await poll.scrollIntoViewIfNeeded()
  await page.screenshot({ path: test.info().outputPath('voted.png') })
  await page.reload() // it is stored, not only shown
  await expect(poll.getByRole('button', { name: 'Konoba kod Mate, 4 votes' })).toHaveAttribute('aria-pressed', 'true')
  await poll.getByRole('button', { name: /^Nosimo sendviče/ }).click() // back to how the other tests know it
  await expect(poll.getByRole('button', { name: 'Konoba kod Mate, 3 votes' })).toBeVisible()

  await page.getByRole('button', { name: 'Chat menu' }).click()
  await page.getByRole('button', { name: 'Create poll' }).click()
  const sheet = page.getByRole('dialog', { name: 'Create poll' })
  await sheet.getByLabel('Question').fill('Kad idemo?')
  await sheet.getByLabel('Option 1').fill('Petak')
  await expect(sheet.getByRole('button', { name: 'Send poll' })).toBeDisabled()
  await sheet.getByLabel('Option 2').fill('Subota')
  await expect(sheet.getByLabel('Option 3')).toBeVisible()
  await page.screenshot({ path: test.info().outputPath('create.png') })
  await sheet.getByRole('button', { name: 'Send poll' }).click()
  await expect(sheet).toHaveCount(0)
  await expect(page.locator('.msg.me', { hasText: 'Kad idemo?' }).getByRole('button', { name: 'Petak, 0 votes' })).toBeVisible({ timeout: 4000 })
})

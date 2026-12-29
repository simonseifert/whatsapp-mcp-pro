import { expect, test } from '@playwright/test'
import { signIn } from './helpers.js'

test('tapping the chat name opens group info, and a member opens their chat', async ({ page }) => {
  await signIn(page)
  await page.locator('.row .name', { hasText: 'Ekipa za vikend' }).click()
  await page.getByRole('button', { name: 'Chat info' }).click()
  const sheet = page.getByRole('dialog', { name: 'Group info' })
  await expect(sheet.getByText('Izleti subotom')).toBeVisible()
  await expect(sheet.getByText('5 members')).toBeVisible()
  await expect(sheet.getByRole('listitem').first()).toContainText('You')
  await expect(sheet.getByRole('listitem').nth(1)).toContainText('Admin')
  const row = sheet.getByRole('link', { name: /Ivana/ })
  expect((await row.boundingBox())?.height).toBeGreaterThanOrEqual(44)
  await page.screenshot({ path: test.info().outputPath('group-info.png') })
  await row.click()
  await expect(sheet).toHaveCount(0)
  await expect(page.getByRole('heading', { name: 'Ivana' })).toBeVisible()
  await page.getByRole('button', { name: 'Chat menu' }).click()
  await page.getByRole('button', { name: 'Info', exact: true }).click()
  await expect(page.getByRole('dialog', { name: 'Contact info' }).getByText('+385910000009')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).toHaveCount(0)
})

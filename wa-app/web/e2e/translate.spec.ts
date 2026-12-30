import { expect, test } from '@playwright/test'
import { signIn } from './helpers.js'

test('translate a message and hide it again', async ({ page }) => {
  await signIn(page)
  await page.route('**/translate', (route) => route.fulfill({ json: { text: 'I can take another car, shall we leave around 9?' } }))
  await page.locator('.row .name', { hasText: 'Ekipa za vikend' }).click()
  const message = page.locator('[data-message-id="E02"]')
  const menu = async (item: string) => {
    await message.getByRole('button', { name: 'Message options' }).focus()
    await page.keyboard.press('Enter')
    await page.getByRole('dialog', { name: 'Message actions' }).getByRole('button', { name: item, exact: true }).click()
  }
  await menu('Translate')
  await expect(message).toContainText('I can take another car')
  await expect(message).toContainText('Ja mogu drugi auto')
  await page.screenshot({ path: test.info().outputPath('translated.png') })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await menu('Hide translation')
  await expect(message).not.toContainText('I can take another car')
})

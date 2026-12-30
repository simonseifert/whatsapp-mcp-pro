import { expect, test } from '@playwright/test'
import { signIn } from './helpers.js'

test('translate the text of a voice message', async ({ page }) => {
  await signIn(page)
  await page.route('**/api/transcripts/**', (route) => route.fulfill({ json: { text: 'Vidimo se u subotu oko devet, ja vozim.', language: 'hr' } }))
  await page.route('**/translate', (route) => route.fulfill({ json: { text: 'See you on Saturday around nine, I am driving.' } }))
  await page.locator('.row .name', { hasText: 'Ekipa za vikend' }).click()
  const voice = page.locator('.voice').first()
  await voice.getByRole('button', { name: 'Show text' }).click()
  await voice.getByRole('button', { name: 'Translate', exact: true }).click()
  await expect(voice.getByText('See you on Saturday around nine')).toBeVisible()
  await expect(voice.getByText('Vidimo se u subotu')).toBeVisible()
  const left = (el: Element) => el.getBoundingClientRect().left + parseFloat(getComputedStyle(el).paddingLeft)
  expect(await voice.locator('.translation .txt').evaluate(left)).toBeCloseTo(await voice.locator('.vtext').evaluate(left), 0)
  await page.screenshot({ path: test.info().outputPath('voice-translated.png') })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await voice.getByRole('button', { name: 'Hide text' }).click()
  await expect(voice.getByText('See you on Saturday around nine')).toHaveCount(0)
})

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

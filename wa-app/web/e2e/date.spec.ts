import { expect, test } from '@playwright/test'
import { signIn } from './helpers.js'

test('go to the first message, then read on to the newest without a gap', async ({ page }) => {
  await signIn(page)
  await page.locator('.row .name', { hasText: 'Marta Dugi' }).click()
  await expect(page.locator('.msg').last()).toContainText('Filler message 150')
  await page.getByRole('button', { name: 'Search in chat' }).click()
  await page.screenshot({ path: test.info().outputPath('bar.png') })
  await page.getByRole('button', { name: 'Go to date' }).click()
  const sheet = page.getByRole('dialog', { name: 'Go to date' })
  await expect(sheet.getByRole('button', { name: /^First message/ })).toBeVisible()
  await page.screenshot({ path: test.info().outputPath('sheet.png') })
  await sheet.getByRole('button', { name: /^First message/ }).click()
  await expect(sheet).toHaveCount(0)
  const first = page.locator('.msg', { hasText: 'Filler message 001' })
  await expect(first).toBeInViewport()
  await expect(page.locator('.day').first()).toBeInViewport()
  await page.screenshot({ path: test.info().outputPath('landed.png') })
  const pill = (await page.getByRole('button', { name: 'Jump to latest' }).boundingBox())!
  const box = (await page.getByLabel('Message', { exact: true }).boundingBox())!
  expect(pill.y + pill.height).toBeLessThanOrEqual(box.y)

  // Read on: a page that loads below must not move what is on screen.
  const place = `(() => {
    const pane = document.querySelector('.msgs').getBoundingClientRect()
    const el = [...document.querySelectorAll('.msg')].find((m) => m.getBoundingClientRect().top >= pane.top)
    return el.dataset.messageId + ' ' + Math.round(el.getBoundingClientRect().top - pane.top)
  })()`
  const loaded = page.waitForResponse((r) => r.url().includes('after='))
  await page.evaluate("document.querySelector('.msgs').scrollTop += 900")
  const before = await page.evaluate(place)
  await loaded
  await page.waitForTimeout(200)
  expect(await page.evaluate(place)).toBe(before)

  await expect(async () => {
    await page.evaluate("document.querySelector('.msgs').scrollTop = 1e7")
    await expect(page.locator('.msg').last()).toContainText('Filler message 150', { timeout: 300 })
  }).toPass()
  await expect(page.getByRole('button', { name: 'Jump to latest' })).toHaveCount(0)
  const texts = await page.locator('.msg').allTextContents()
  expect(texts.map((t) => Number(/Filler message (\d{3})/.exec(t)?.[1]))).toEqual(Array.from({ length: 150 }, (_, i) => i + 1))
})

test('go to a day from the chat menu', async ({ page }) => {
  await signIn(page)
  await page.locator('.row .name', { hasText: 'Ekipa za vikend' }).click()
  await expect(page.locator('.msg').last()).toBeVisible()
  await page.getByRole('button', { name: 'Chat menu' }).click()
  await page.getByRole('button', { name: 'Go to date' }).click()
  const sheet = page.getByRole('dialog', { name: 'Go to date' })
  const day = sheet.getByLabel('Day')
  await expect(day).toHaveAttribute('min', /^\d{4}-\d\d-\d\d$/)
  await day.fill((await day.getAttribute('min'))!)
  await sheet.getByRole('button', { name: 'Go', exact: true }).click()
  await expect(sheet).toHaveCount(0)
  await expect(page.locator('.msg').first()).toBeInViewport()
})

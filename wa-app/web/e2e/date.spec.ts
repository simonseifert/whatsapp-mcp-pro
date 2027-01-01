import { expect, test } from '@playwright/test'
import { signIn } from './helpers.js'
import { FakeBridge, MARTA, forgetAppRead } from './store.js'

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

test('messages below the view are not marked read when reading on reaches the end', async ({ page }) => {
  const bridge = new FakeBridge()
  const reads: string[] = []
  page.on('request', (r) => {
    if (r.method() === 'POST' && r.url().endsWith('/read')) reads.push(r.url())
  })
  try {
    await signIn(page)
    await page.locator('.row .name', { hasText: 'Marta Dugi' }).click()
    await expect(page.locator('.msg').last()).toContainText('Filler message 150')
    const id = await page.locator('.msg', { hasText: 'Filler message 110' }).getAttribute('data-message-id')
    await page.goto('/')
    for (let i = 0; i < 20; i++) bridge.insert(MARTA, `below${i}`, `Below ${i}`)
    // The last page is held back until the reader sits at the end of the window.
    let release = () => {}
    const held = new Promise<void>((resolve) => (release = resolve))
    await expect(page.locator('.row', { hasText: 'Below' })).toBeVisible()
    await page.route('**/messages?after=*', async (route) => {
      await held
      await route.continue()
    })
    reads.length = 0
    await page.goto(`/chat/${encodeURIComponent(MARTA)}?around=${id}`)
    await expect(page.locator('.msg', { hasText: 'Filler message 110' })).toBeInViewport()
    await page.evaluate("document.querySelector('.msgs').scrollTop = 1e7")
    await page.waitForTimeout(300)
    release()
    await expect(page.locator('.msg', { hasText: 'Below 19' })).toHaveCount(1)
    await page.waitForTimeout(1500) // longer than the delay before a read is sent
    expect(reads).toEqual([])
    await page.evaluate("document.querySelector('.msgs').scrollTop = 1e7")
    await expect.poll(() => reads.length).toBe(1)
  } finally {
    bridge.cleanup()
    forgetAppRead(MARTA)
  }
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

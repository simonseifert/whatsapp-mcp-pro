import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { signIn } from './helpers.js'

/** Waits for running animations and transitions to end. */
async function settled(page: Page): Promise<void> {
  await page.evaluate(() => Promise.all(document.getAnimations().map((a) => a.finished.catch(() => undefined))))
}

/** WCAG 2.2 A and AA, as far as a machine can check them. Reported short: rule, how many, and the first element. */
async function problems(page: Page): Promise<string[]> {
  await settled(page) // colours read halfway through a fade are not the real ones
  const { violations } = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
    // A poll's visible count is a bare "3"; its name says "3 votes" on purpose.
    .disableRules(['label-content-name-mismatch'])
    .analyze()
  return violations.flatMap((v) => v.nodes.map((n) => `${v.id}: ${n.target.join(' ')} | ${n.any[0]?.message ?? n.all[0]?.message ?? v.help}`))
}

for (const theme of ['light', 'dark'] as const) {
  test(`${theme}: no accessibility problems a machine can find`, async ({ page }) => {
    test.setTimeout(90_000)
    await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' })
    const check = async (name: string) => expect.soft(await problems(page), name).toEqual([])

    await page.goto('/')
    await expect(page.getByLabel('Passphrase', { exact: true })).toBeVisible()
    await check('login')
    await signIn(page)
    await expect(page.locator('.row').first()).toBeVisible()
    await check('chat list')

    await page.locator('.row .name', { hasText: 'Marta Dugi' }).click()
    await expect(page.locator('.msg').last()).toBeVisible()
    await check('chat')
    await page.getByRole('button', { name: 'Chat menu' }).click()
    await check('chat menu')
    await page.getByRole('button', { name: 'Catch me up' }).click()
    await expect(page.getByRole('dialog', { name: 'Catch me up' })).toBeVisible()
    await check('catch me up')
    await page.keyboard.press('Escape')
    await page.getByRole('button', { name: 'Chat menu' }).click()
    await page.getByRole('button', { name: 'Info', exact: true }).click()
    await expect(page.getByRole('dialog', { name: 'Contact info' })).toBeVisible()
    await check('contact info')
    await page.keyboard.press('Escape')
    await page.getByRole('link', { name: 'Back to chats' }).click()

    await page.locator('.row .name', { hasText: 'Ekipa za vikend' }).click() // every message kind
    await expect(page.locator('.msg').last()).toBeVisible()
    await check('group chat')
    await page.getByRole('button', { name: 'Message options' }).first().focus()
    await page.keyboard.press('Enter')
    await expect(page.getByRole('dialog', { name: 'Message actions' })).toBeVisible()
    await check('message menu')
    await page.route('**/translate', (route) => route.fulfill({ json: { text: 'Who is driving on Saturday?' } }))
    await page.getByRole('button', { name: 'Translate', exact: true }).click()
    await expect(page.getByText('Who is driving on Saturday?')).toBeVisible()
    await check('translation')
    await page.getByRole('button', { name: 'Message options' }).first().focus()
    await page.keyboard.press('Enter')
    await page.getByRole('button', { name: 'Remind me' }).click()
    await expect(page.getByRole('dialog', { name: 'Remind me' })).toBeVisible()
    await check('remind me')
    await page.keyboard.press('Escape')
    await page.getByRole('button', { name: 'Search in chat' }).click()
    await page.getByRole('button', { name: 'Go to date' }).click()
    await expect(page.getByRole('dialog', { name: 'Go to date' })).toBeVisible()
    await check('go to date')
    await page.keyboard.press('Escape')
    await page.getByRole('link', { name: 'Back to chats' }).click()

    for (const tab of await page.getByRole('navigation').getByRole('link').all()) {
      const name = (await tab.textContent()) ?? ''
      await tab.click()
      await page.waitForLoadState('networkidle').catch(() => undefined)
      await check(`tab ${name}`)
    }
  })
}

test('the message menu works from the keyboard and gives the focus back', async ({ page }) => {
  await signIn(page)
  await page.locator('.row .name', { hasText: 'Ekipa za vikend' }).click()
  const options = page.locator('[data-message-id="E02"]').getByRole('button', { name: 'Message options' })
  await options.focus()
  await page.keyboard.press('Enter')
  const menu = page.getByRole('dialog', { name: 'Message actions' })
  await expect(menu.getByRole('button', { name: 'React 👍' })).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(menu).toHaveCount(0)
  await expect(options).toBeFocused()
  await expect(page.locator('[data-message-id="E02"] > .sr-only')).toHaveText('You')
})

test.describe('touch screen with a keyboard', () => {
  test.use({ isMobile: true, hasTouch: true })
  test('the message options are hidden until the keyboard reaches them', async ({ page }) => {
    await signIn(page)
    await page.locator('.row .name', { hasText: 'Ekipa za vikend' }).click()
    await expect(page.locator('.msg').last()).toBeVisible()
    await settled(page) // the chat slides in
    expect(await page.evaluate(() => matchMedia('(hover: none)').matches)).toBe(true)
    for (const id of ['E02', 'E03']) {
      const options = page.locator(`[data-message-id="${id}"]`).getByRole('button', { name: 'Message options' })
      await page.getByRole('textbox', { name: 'Message' }).focus()
      await page.keyboard.press('Shift+Tab') // a real key: only then does focus count as the keyboard's
      expect((await options.boundingBox())?.width).toBe(1)
      await options.focus()
      const box = (await options.boundingBox())!
      expect(box.width).toBeGreaterThanOrEqual(44)
      expect(box.x).toBeGreaterThanOrEqual(0)
      expect(box.x + box.width).toBeLessThanOrEqual(375)
      expect(await options.evaluate((e) => getComputedStyle(e).clipPath)).toBe('none')
    }
  })
})

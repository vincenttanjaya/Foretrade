import { expect, expectAccessible, expectNoHorizontalScroll, test } from './fixtures'
import { API_URL } from './mock-api'
import type { Page } from './fixtures'

const shots = process.env.REASONS_SHOTS // a directory for the review screenshots, when set
const shot = async (page: Page, name: string, dialog = false) => {
  if (!shots) return
  const size = page.viewportSize()!
  // The shell scrolls <main>, not the page: grow the window to its content for one full picture.
  const height = await page.locator(dialog ? 'dialog[open]' : '#main').evaluate((el) => el.scrollHeight)
  await page.setViewportSize({ width: size.width, height: Math.max(size.height, height + 80) })
  await page.waitForTimeout(400)
  await page.screenshot({ path: `${shots}/${name}-${size.width}.png` })
  await page.setViewportSize(size)
}
const seed = async (page: Page) => (await (await page.request.post(`${API_URL}/__e2e/reasons`, { data: {} })).json()).ids as Record<string, string>

test('a reason from an idea to the record', { tag: '@mobile' }, async ({ page, isMobile }) => {
  await page.goto('/ideas/PFE')
  await expect(page.getByRole('button', { name: 'Save my reason' })).toBeVisible()
  await shot(page, 'idea')
  await page.getByRole('button', { name: 'Save my reason' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel(/Why do you hold it/).fill('The dividend is covered and the new drugs work.')
  await dialog.getByRole('checkbox', { name: 'The price closes below' }).check()
  await dialog.getByRole('textbox', { name: 'The price closes below, USD' }).fill('18')
  await dialog.getByRole('checkbox', { name: 'Operating margin falls by more than' }).check()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await shot(page, 'save', true)
  await dialog.getByRole('button', { name: 'Save my reason' }).click()
  await dialog.getByRole('link', { name: 'Open it' }).click()

  await expect(page.getByRole('heading', { level: 1, name: 'Pfizer' })).toBeVisible()
  await expect(page.getByText('Still true', { exact: true })).toBeVisible()
  await expect(page.getByRole('region', { name: /wrong if/ }).getByRole('listitem')).toHaveCount(2)
  await page.getByRole('button', { name: /Explain the change/ }).click()
  await expect(page.getByText(/The figures do not say why\./)).toBeVisible({ timeout: 15_000 })
  if (isMobile) for (const b of await page.getByRole('main').getByRole('button').all()) expect((await b.boundingBox())!.height, await b.innerText()).toBeGreaterThanOrEqual(44)

  await page.getByRole('button', { name: 'Close it' }).click()
  await dialog.getByRole('radio', { name: 'I was right' }).check()
  await dialog.getByLabel('What happened?').fill('Two of the new drugs were approved.')
  await dialog.getByRole('button', { name: 'Close it' }).click()
  await expect(page.getByText(/How it stood when you closed it/)).toBeVisible()
  await page.getByRole('link', { name: '← My reasons' }).click()
  await page.getByRole('button', { name: 'Closed 1' }).click()
  await expect(page.getByRole('article')).toContainText('Two of the new drugs were approved.')
  await expect(page.getByText(/right 1, partly right 0/)).toBeVisible()
})

for (const scheme of ['light', 'dark'] as const) {
  test(`the list and one broken reason, then and now (${scheme})`, { tag: '@mobile' }, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await page.goto('/ideas')
    const ids = await seed(page)
    await page.getByRole('navigation', { name: 'Ideas', exact: true }).getByRole('link', { name: 'My reasons' }).click()
    await expect(page.getByRole('article')).toHaveCount(5)
    await expect(page.getByRole('article').first()).toContainText('Broken')
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)
    await shot(page, `list-${scheme}`)
    await page.getByRole('article').first().getByRole('link').click()
    await expect(page.getByRole('table', { name: 'Then and now' }).getByRole('row', { name: /Operating margin/ })).toContainText('−3.3 points')
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)
    await shot(page, `reason-${scheme}`)
    await page.goto(`/ideas/reasons/${ids.MSFT}`)
    await expect(page.getByText("Can't tell", { exact: true })).toBeVisible()
    await expectNoHorizontalScroll(page)
    await shot(page, `unknown-${scheme}`)
  })
}

test('a free reason names its market, and a paper position offers one', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/ideas/reasons')
  await expect(page.getByText('Write down why, while you still know.')).toBeVisible()
  await shot(page, 'empty')
  await page.getByRole('button', { name: 'Save a reason' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Market').fill('BTC')
  await dialog.getByLabel('Market').press('Enter')
  await dialog.getByRole('button', { name: 'I gain if it falls' }).click()
  await expect(dialog.getByRole('checkbox', { name: 'The price closes above' })).toBeVisible()
  await dialog.getByLabel(/Why do you hold it/).fill('Too many people borrow to own it.')
  await dialog.getByRole('button', { name: 'Save my reason' }).click()
  await dialog.getByRole('button', { name: 'Done' }).click()
  await expect(page.getByRole('article')).toContainText('Short')

  await page.goto('/account')
  await page.getByRole('button', { name: /^Manage .* position$/ }).first().click()
  await shot(page, 'paper')
  await page.getByRole('button', { name: /^Save my reason for/ }).first().click()
  await dialog.getByLabel('Why do you hold it?').fill('The trend is up.')
  await dialog.getByRole('button', { name: 'Save my reason' }).click()
  await dialog.getByRole('link', { name: 'Open it' }).click()
  await expect(page.getByText('Paper', { exact: true })).toBeVisible()
  await expectNoHorizontalScroll(page)
})

test('a reason from a real position says so', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/live')
  await page.getByLabel('Your PopDEX wallet address').fill('0x1234567890abcdef1234567890abcdef12345678') // the documentation's example, nobody's
  await page.getByRole('button', { name: 'Follow this account' }).click()
  const card = page.getByRole('article', { name: /Real position: TSLA/ })
  await shot(page, 'live')
  await card.getByRole('button', { name: 'Save my reason for TSLA' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Why do you hold it?').fill('Sales fall while the price does not.')
  await dialog.getByRole('button', { name: 'Save my reason' }).click()
  await dialog.getByRole('link', { name: 'Open it' }).click()
  await expect(page.getByRole('region', { name: 'Is my reason still true?' })).toContainText('Sales fall while')
  await expect(page.getByText('Real', { exact: true })).toBeVisible()
  await expect(page.getByText('Short', { exact: true })).toBeVisible()
})

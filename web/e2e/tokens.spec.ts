// Account → Security → Access tokens: make one, see it once, remove it.
import { expect, expectAccessible, expectNoHorizontalScroll, test } from './fixtures'

test('makes an access token, shows it once and removes it', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/account')
  const tokens = page.getByRole('region', { name: 'Access tokens' })
  await tokens.getByLabel('Name').fill('My laptop')
  await tokens.getByLabel('What it can do').selectOption({ label: 'Read and paper trading' })
  await tokens.getByRole('button', { name: 'Create token' }).click()

  const secret = tokens.getByLabel('Your new token')
  await expect(secret).toHaveValue(/^foretrade_[\w-]{43}$/)
  await expect(secret).toBeFocused()
  await expect(tokens.getByLabel('Address to connect to')).toHaveValue(/\/mcp$/)
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  if (process.env.SHOTS) await tokens.screenshot({ path: `${process.env.SHOTS}/new-${page.viewportSize()!.width}.png` })

  // A reload is all it takes to lose it: only its last characters stay.
  const hint = (await secret.inputValue()).slice(-4)
  await page.reload()
  const item = tokens.getByRole('list', { name: 'Your access tokens' }).getByRole('listitem')
  await expect(item).toContainText(`Read and paper trading · ends in ${hint}`)
  await expect(secret).toHaveCount(0)
  await item.getByRole('button', { name: 'Remove My laptop' }).click()
  if (process.env.SHOTS) await page.locator('.card').filter({ has: tokens }).screenshot({ path: `${process.env.SHOTS}/list-${page.viewportSize()!.width}.png` })
  await item.getByRole('button', { name: 'Yes, remove My laptop' }).click()
  await expect(page.getByText('Removed My laptop.')).toBeVisible()
  await expect(item).toHaveCount(0)
})

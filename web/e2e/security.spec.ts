import { expect, expectAccessible, expectNoHorizontalScroll, httpError, test, type Page } from './fixtures'
import { API_URL, DEMO } from './mock-api'

const card = (page: Page) => page.locator('.card').filter({ has: page.getByRole('heading', { name: 'Password and sessions' }) })
const NEW = 'a-brand-new-passphrase'

test.describe('a wrong current password', () => {
  test.use({ allowedErrors: [httpError(400)] })

  test('stays on the page, then the right one changes the password', { tag: '@mobile' }, async ({ page }) => {
    await page.goto('/account')
    const security = card(page)
    const current = security.getByLabel('Current password', { exact: true })
    await current.fill('not-my-password')
    await security.getByLabel('New password', { exact: true }).fill(NEW)
    await security.getByLabel('Confirm new password', { exact: true }).fill(NEW)
    await security.getByRole('button', { name: 'Change password' }).click()
    await expect(security.getByRole('alert')).toHaveText("That isn't your current password.")
    await expect(current).toBeFocused()
    await expect(page).toHaveURL('/account') // a refused guess is not an ended session

    await current.fill(DEMO.password)
    await security.getByRole('button', { name: 'Change password' }).click()
    await expect(security.getByRole('status')).toHaveText("Password changed. You're still signed in here, and 2 other sessions were signed out.")
    await expect(current).toHaveValue('')
    // The new password is the current one now.
    const again = await page.request.post(`${API_URL}/api/me/password`, { data: { currentPassword: NEW, newPassword: DEMO.password } })
    expect(await again.json()).toEqual({ revoked: 0, devices: 0 })
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)
  })
})

test('signing out other sessions asks first and returns focus to its button', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/account')
  const start = card(page).getByRole('button', { name: 'Sign out other sessions' })
  const dialog = page.getByRole('dialog', { name: 'Sign out other sessions?' })
  await start.click()
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(start).toBeFocused()

  await start.click()
  await dialog.getByRole('button', { name: 'Sign out others' }).click()
  await expect(page.getByText('Signed out 2 other sessions.')).toBeVisible()
  await expect(dialog).toHaveCount(0)
  await expect(start).toBeFocused()
  await expectNoHorizontalScroll(page)
})

test("a managed account reads why its password can't change here", async ({ page }) => {
  await page.route(`${API_URL}/api/me`, async (route) => {
    const res = await route.fetch()
    const body = await res.json()
    await route.fulfill({ response: res, json: { ...body, user: { ...body.user, managed: true } } })
  })
  await page.goto('/account')
  await expect(card(page)).toContainText("This account's password is set in the server's environment (.env)")
  await expect(card(page).getByRole('form', { name: 'Create an access token' })).toBeVisible() // the last to load: what is missing below stays missing
  await expect(card(page).locator('input[type="password"]')).toHaveCount(0)
  await expect(card(page).getByRole('button', { name: 'Change password' })).toHaveCount(0)
  await expect(card(page).getByRole('button', { name: 'Sign out other sessions' })).toBeEnabled()
})

import type { Page } from '@playwright/test'
import { expect, expectAccessible, expectNoHorizontalScroll, test } from './fixtures'

// Made up; what the mock exchange says of a key is told by its end (mock-exchange-keys.ts).
const key = (end: string) => 'Example0Key0Of0Nobody' + end
const SECRET = 'Example0Secret0Of0Nobody0At0All'

async function start(page: Page, exchange: string) {
  await page.goto('/live')
  await page.getByRole('button', { name: exchange, exact: true }).click()
}

test.describe('exchange keys', () => {
  test.use({ allowedErrors: [/status of (400|409)/] })

  test('a key that can trade is refused, one that can only read is used and never shown again', { tag: '@mobile' }, async ({ page }) => {
    await start(page, 'Binance')
    await expect(page.getByText('leave only Enable Reading ticked')).toBeVisible()
    await expect(page.getByText('Never tick Enable Futures')).toBeVisible()
    await expect(page.getByText('does not say clearly whether such a key shows your futures')).toBeVisible()
    await expect(page.getByLabel('Passphrase')).toHaveCount(0)
    await expect(page.getByLabel('Secret key')).toHaveAttribute('type', 'password')
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)

    const submit = page.getByRole('button', { name: 'Check the key and add the account' })
    await expect(submit).toBeDisabled()
    await page.getByLabel('Secret key').fill(SECRET)
    for (const [end, why] of [['TRADE', 'untick: Enable Futures, Enable Withdrawals'], ['DOWN', 'could not be checked and was not kept'], ['BLIND', 'Do not tick Enable Futures']]) {
      await page.getByLabel('API key').fill(key(end))
      await submit.click()
      await expect(page.getByRole('alert')).toContainText(why)
    }
    await expectNoHorizontalScroll(page)

    await page.getByLabel('API key').fill(key('OPEN'))
    await submit.click()
    const account = page.getByRole('region', { name: 'Real account Binance' })
    await expect(account.getByText('Real', { exact: true })).toBeVisible()
    await expect(page.getByRole('article')).toHaveCount(4)
    await account.getByRole('button', { name: 'Manage Binance' }).click()
    await expect(account).toContainText('Key …OPEN could only read when checked 4 min ago. It works from any address.')
    expect(await page.content()).not.toContain(SECRET)
    expect(await page.content()).not.toContain(key('OPEN'))
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)

    await account.getByRole('button', { name: 'Remove account' }).click()
    await expect(page.getByRole('dialog', { name: 'Remove Binance?' })).toContainText('and the key')
  })

  test('a key that gained rights is said, and another one takes its place', { tag: '@mobile' }, async ({ page }) => {
    await start(page, 'Bitget')
    await page.getByLabel('API key').fill(key('GOOD'))
    await page.getByLabel('Secret key').fill(SECRET)
    const submit = page.getByRole('button', { name: 'Check the key and add the account' })
    await expect(submit).toBeDisabled()
    await page.getByLabel('Passphrase').fill('a phrase of mine')
    await submit.click()
    await expect(page.getByRole('region', { name: 'Real account Bitget' })).toBeVisible()

    await page.route('**/api/live', async (route) => {
      const res = await route.fetch()
      const body = await res.json()
      await route.fulfill({ response: res, json: { ...body, accounts: body.accounts.map((a: object) => ({ ...a, problem: 'key_rights', key: null })) } })
    })
    await page.reload()
    const account = page.getByRole('region', { name: 'Real account Bitget' })
    await expect(account.getByRole('status')).toContainText('The key could do more than read, so Foretrade deleted its copy.')
    await page.unroute('**/api/live')
    await account.getByRole('button', { name: 'Enter a new key for Bitget' }).click()
    const dialog = page.getByRole('dialog', { name: 'A new key for Bitget' })
    await expectNoHorizontalScroll(page)
    await dialog.getByLabel('API key').fill(key('GOOD2'))
    await dialog.getByLabel('Secret key').fill(SECRET)
    await dialog.getByLabel('Passphrase').fill('a phrase of mine')
    await dialog.getByRole('button', { name: 'Check the key and use it' }).click()
    await expect(dialog).toHaveCount(0)
    await expect(account.getByRole('button', { name: /new key/ })).toHaveCount(0)
  })

  test("a wallet's private key or seed phrase never leaves the browser", async ({ page }) => {
    const sent: string[] = []
    page.on('request', (r) => void (r.method() !== 'GET' && sent.push(r.url())))
    await start(page, 'Bitget')
    for (const [field, secret] of [['API key', '0x' + 'ab12'.repeat(16)], ['Secret key', 'test test test test test test test test test test test junk']]) {
      await page.getByLabel(field).fill(secret)
      await expect(page.getByRole('alert')).toContainText('was not sent and not saved')
      await expect(page.getByLabel(field)).toHaveValue('')
    }
    expect(sent.filter((r) => r.includes('/api/live'))).toEqual([])
  })
})

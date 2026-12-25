import { expect, expectAccessible, expectNoHorizontalScroll, httpError, test } from './fixtures'

// The example address of PopDEX's documentation, and one the mock knows no account for.
const WALLET = '0x1234567890abcdef1234567890abcdef12345678'
const NOBODY = '0x1234567890abcdef1234567890abcdef12340000'

test.describe('my trades', () => {
  test.use({ allowedErrors: [httpError(400)] })

  test('an account followed by its address shows the position closest to liquidation first', { tag: '@mobile' }, async ({ page }) => {
    await page.goto('/live')
    await expect(page.getByRole('heading', { name: 'My trades', level: 1 })).toBeVisible()
    await expect(page.getByText('can never trade it')).toBeVisible()
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)

    const address = page.getByLabel('Your PopDEX wallet address')
    await address.fill('0x1234')
    await page.getByRole('button', { name: 'Follow this account' }).click()
    await expect(page.getByRole('alert')).toContainText('0x followed by 40 characters')
    await address.fill(NOBODY)
    await page.getByRole('button', { name: 'Follow this account' }).click()
    await expect(page.getByRole('alert')).toContainText('no account at this address')
    await address.fill(WALLET)
    await page.getByLabel('Name (optional)').fill('Main')
    await page.getByRole('button', { name: 'Follow this account' }).click()

    const cards = page.getByRole('article')
    await expect(cards).toHaveCount(4)
    await expect(cards.nth(0)).toHaveAccessibleName('Real position: SMSN long 20×')
    await expect(cards.nth(1)).toHaveAccessibleName('Real position: TSLA short 10×')
    await expect(cards.nth(0)).toContainText('No stop set.')
    await expect(cards.nth(0)).toContainText('Very close')
    await expect(cards.nth(1)).toContainText('Liquidation comes before this stop')
    await expect(cards.nth(2)).toContainText('$165.00 · 8.3% away · -$825.00 from here')
    for (const card of await cards.all()) await expect(card.getByText('Real', { exact: true })).toBeVisible()
    await expect(page.getByText('2 of 4 have no stop.')).toBeVisible()
    const account = page.getByRole('region', { name: 'Real account Main' })
    await expect(account).toContainText('Real leverage')
    await expect(account).toContainText('positions are set to 5×, 10×, 20×')
    await cards.nth(0).getByRole('button', { name: /^Details/ }).click()
    await expect(cards.nth(0)).toContainText('Funding so far')
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)

    await page.getByText(/^Latest trades/).click()
    await expect(page.getByText('Sold 0.02 BTC')).toBeVisible()
    await cards.nth(2).getByRole('link', { name: 'NVDA' }).click()
    await expect(page).toHaveURL(/\/trade\/NVDA$/)
    await page.goBack()

    await account.getByRole('button', { name: 'Manage Main' }).click()
    await account.getByRole('button', { name: 'Remove account' }).click()
    const dialog = page.getByRole('dialog', { name: 'Remove Main?' })
    await expect(dialog).toContainText("can't be undone")
    await dialog.getByRole('button', { name: 'Remove account' }).click()
    await expect(page.getByRole('heading', { name: 'Bring in what you hold' })).toBeVisible()
  })

  test('a private key or a seed phrase never leaves the browser', async ({ page }) => {
    const sent: string[] = []
    page.on('request', (r) => void (r.method() === 'POST' && sent.push(r.url() + (r.postData() ?? ''))))
    await page.goto('/live')
    const address = page.getByLabel('Your PopDEX wallet address')
    for (const secret of ['0x' + 'ab12'.repeat(16), 'test test test test test test test test test test test junk']) {
      await address.fill(secret)
      await expect(page.getByRole('alert')).toContainText('was not sent and not saved')
      await expect(page.getByRole('alert')).toContainText('treat it as exposed')
      await expect(address).toHaveValue('')
      expect(await page.content()).not.toContain(secret)
    }
    expect(sent.filter((r) => r.includes('/api/live'))).toEqual([])
  })

  test('a position entered by hand is edited, closed and kept in the trades', { tag: '@mobile' }, async ({ page }) => {
    await page.goto('/live')
    await page.getByRole('button', { name: 'By hand' }).click()
    await page.getByRole('button', { name: 'Add this position' }).click()
    await expect(page.getByRole('alert')).toContainText('Fill in the symbol')
    await page.getByLabel('Symbol').fill('nvda')
    await page.getByLabel('Size, in units').fill('1,000')
    await page.getByLabel('Entry price').fill('170')
    await expect(page.getByText('$170,000.00 in all')).toBeVisible()
    await page.getByLabel('Leverage setting').fill('20')
    await expect(page.getByText('$8,500.00 margin')).toBeVisible()
    await expectNoHorizontalScroll(page)
    await page.getByRole('button', { name: 'Add this position' }).click()

    const card = page.getByRole('article', { name: 'Real position: NVDA long 20×' })
    await expect(card).toContainText('Liquidation, estimated')
    await expect(card).toContainText('No stop set.')
    await card.getByRole('button', { name: 'Edit NVDA long 20×' }).click()
    const edit = page.getByRole('dialog', { name: 'Edit NVDA' })
    await edit.getByLabel('Stop (optional)').fill('168')
    await edit.getByRole('button', { name: 'Save' }).click()
    await expect(card).toContainText('$168.00')

    await card.getByRole('button', { name: 'Close NVDA long 20×' }).click()
    const close = page.getByRole('dialog', { name: 'Closed NVDA?' })
    await close.getByLabel('Closed at price').fill('180')
    await expect(close.getByText('+$10,000.00')).toBeVisible()
    await close.getByRole('button', { name: 'Record it as closed' }).click()
    await expect(page.getByRole('heading', { name: 'Nothing open' })).toBeVisible()
    await page.getByText('Latest trades (2 stored)').click()
    await expect(page.getByText('Sold 1,000 NVDA')).toBeVisible()
  })

  test('a file is shown before it is imported, and adds nothing twice', async ({ page }) => {
    const file = (rows: string) => ({ name: 'trades.csv', mimeType: 'text/csv', buffer: Buffer.from(`time,symbol,side,qty,price\n${rows}`) })
    const good = '2026-12-01 10:00:00,TSLAUSDT,buy,10,380\n2026-12-02 10:00:00,TSLAUSDT,sell,4,390'
    await page.goto('/live')
    await page.getByRole('button', { name: 'From a file' }).click()
    await page.getByLabel('Trade history file').setInputFiles({ name: 'x.csv', mimeType: 'text/csv', buffer: Buffer.from('a,b\n1,2') })
    await expect(page.getByRole('alert')).toContainText('No header row found')
    await page.getByLabel('Trade history file').setInputFiles(file(`${good}\n2026-12-03 10:00:00,TSLAUSDT,hold,1,1`))
    const what = page.getByRole('region', { name: 'What the file holds' })
    await expect(what).toContainText('2 trades from')
    await expect(what).toContainText('TSLA long, 6 at $380.00')
    await expect(what).toContainText('1 of 3 rows can\'t be read')
    await expect(page.getByLabel("The file's times are in")).toHaveValue('0')
    await what.getByRole('button', { name: 'Import 2 trades' }).click()
    await expect(page.getByRole('article', { name: 'Real position: TSLA long' })).toContainText('Unknown: a file of trades does not tell.')

    await page.getByRole('button', { name: 'Add', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: 'Add real trades' })
    await dialog.getByRole('button', { name: 'From a file' }).click()
    await dialog.getByLabel('Trade history file').setInputFiles(file(good))
    await expect(dialog).toContainText('2 of them stored already')
    await dialog.getByRole('button', { name: 'Import 2 trades' }).click()
    await expect(page.getByText('0 trades added, 2 were there already.')).toBeVisible()
  })
})

test('an exchange that does not answer is said, with the age of the numbers', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/live')
  await page.getByLabel('Your PopDEX wallet address').fill(WALLET)
  await page.getByRole('button', { name: 'Follow this account' }).click()
  await expect(page.getByRole('article')).toHaveCount(4)
  await page.route('**/api/live', async (route) => {
    const res = await route.fetch()
    const body = await res.json()
    const old = new Date(Date.parse(body.at) - 5 * 60_000).toISOString()
    await route.fulfill({ response: res, json: { ...body, accounts: body.accounts.map((a: object) => ({ ...a, problem: 'unreachable', syncedAt: old })) } })
  })
  await page.reload()
  await expect(page.getByText('PopDEX is not answering. These numbers are 5 min old.').filter({ visible: true }).first()).toBeVisible()
  await expect(page.getByRole('article')).toHaveCount(4)
})

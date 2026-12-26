// Phones only: every control is a 44 px finger target, and no field is small enough for iOS to zoom the page into it.
import { expect, test, type Page } from './fixtures'
import { LEGACY_STRATEGY, SEED } from './mock-api'

/** What a finger would miss: a control under 44 px whose neighbourhood (±21 px of its centre) doesn't hit it either. */
const misses = (page: Page) =>
  page.evaluate(() => {
    const found: string[] = []
    for (const el of document.querySelectorAll<HTMLElement>('main :is(button, a[href], input, select, textarea, summary)')) {
      const style = getComputedStyle(el)
      const name = el.getAttribute('aria-label') || el.textContent?.trim() || el.id
      if (!el.getClientRects().length || style.visibility === 'hidden' || style.opacity === '0' || el.closest('.sr-only')) continue
      if (el.matches(':disabled, #tv-attr-logo')) continue // the chart library's own credit link
      if (el.matches('select, textarea, input:not([type=checkbox], [type=radio], [type=range], [type=file])') && parseFloat(style.fontSize) < 16)
        found.push(`${name}: ${style.fontSize} text`)
      // Targets inside a sentence are exempt (WCAG 2.5.8). The positions table and the chart keep their own tests.
      if ((el.matches('a') && style.display.startsWith('inline') && el.closest('p, li')) || el.closest('table')) continue
      const area = el.closest('label') ?? el
      area.scrollIntoView({ block: 'center', inline: 'center' })
      const r = area.getBoundingClientRect()
      const hit = (dx: number, dy: number) => {
        const at = document.elementFromPoint(r.left + r.width / 2 + dx, r.top + r.height / 2 + dy)
        return !!at && (area.contains(at) || at.closest('label')?.control === el)
      }
      if ((r.height < 43.5 && !(hit(0, -21) && hit(0, 21))) || (r.width < 43.5 && !(hit(-21, 0) && hit(21, 0))))
        found.push(`${name}: ${Math.round(r.width)}×${Math.round(r.height)}`)
    }
    return found
  })

// ponytail: '/account' joins once its notification checkboxes are 44 px tall too.
const PAGES = [
  '/today', '/', `/chat/${SEED.chat}`, '/news', '/signals', '/signals?tab=alerts', '/screener', '/forecasts', '/forecasts?tab=markets',
  '/forecasts/new', '/strategies', '/strategies?tab=top', '/strategies?tab=arena', `/strategies/${LEGACY_STRATEGY}`, '/portfolios',
  `/portfolios/${SEED.portfolio}`, '/automations', '/risk',
]

for (const path of PAGES) {
  test(`${path} fits a finger`, { tag: '@mobile' }, async ({ page, isMobile }) => {
    test.skip(!isMobile, 'touch screens only')
    await page.goto(path)
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
    await page.waitForLoadState('networkidle')
    expect(await misses(page)).toEqual([])
  })
}

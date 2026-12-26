// What a phone gets wrong and a machine can measure, for one page as it stands. phone.spec.ts runs it over every page.
import type { Page } from '@playwright/test'

/** Everything wrong with the open page (or the dialog on top of it), one readable line each. Empty = fine. */
export const phoneProblems = (page: Page): Promise<string[]> =>
  page.evaluate(() => {
    const found = new Set<string>()
    const dialog = [...document.querySelectorAll<HTMLElement>('dialog[open], [popover]:popover-open, [role=dialog]')].at(-1)
    const root = dialog ?? document.body
    const width = document.documentElement.clientWidth

    const paint = document.createElement('canvas').getContext('2d', { willReadFrequently: true })!
    type RGBA = [number, number, number, number]
    /** Any CSS colour, color-mix() and oklab() too, as the browser would paint it. */
    const rgba = (css: string): RGBA => {
      paint.clearRect(0, 0, 1, 1)
      paint.fillStyle = css
      paint.fillRect(0, 0, 1, 1)
      const [r, g, b, a] = paint.getImageData(0, 0, 1, 1).data
      return [r!, g!, b!, a! / 255]
    }
    const over = (top: RGBA, under: RGBA): RGBA => [0, 1, 2].map((i) => top[i]! * top[3] + under[i]! * (1 - top[3])).concat(1) as RGBA
    const ancestors = (el: Element) => {
      const list: HTMLElement[] = []
      for (let at: Element | null = el; at; at = at.parentElement) list.push(at as HTMLElement)
      return list
    }
    const behind = (el: Element): RGBA | null => {
      const layers: RGBA[] = []
      for (const at of ancestors(el)) {
        const style = getComputedStyle(at)
        if (style.backgroundImage !== 'none') return null // a picture or a gradient: not measured
        const colour = rgba(style.backgroundColor)
        if (colour[3] > 0) layers.push(colour)
        if (colour[3] > 0.995) break
      }
      return layers.reverse().reduce((under, top) => over(top, under), rgba(getComputedStyle(document.body).backgroundColor))
    }
    const light = ([r, g, b]: RGBA) => {
      const [x, y, z] = [r, g, b].map((v) => (v / 255 <= 0.04045 ? v / 255 / 12.92 : ((v / 255 + 0.055) / 1.055) ** 2.4))
      return 0.2126 * x! + 0.7152 * y! + 0.0722 * z!
    }
    const name = (el: Element) => (el.getAttribute('aria-label') || el.textContent?.trim().replace(/\s+/g, ' ') || el.id || el.tagName.toLowerCase()).slice(0, 48)
    const shown = (el: HTMLElement) => {
      const r = el.getBoundingClientRect()
      // Screen-reader text is clipped to a pixel; a collapsed or hidden part has no box.
      return r.width > 1 && r.height > 1 && el.checkVisibility({ opacityProperty: true, visibilityProperty: true }) && !el.closest('.sr-only, .max-md\\:sr-only, [aria-hidden=true] canvas')
    }
    const scrolls = (el: HTMLElement) => el.scrollWidth > el.clientWidth + 1 && /auto|scroll/.test(getComputedStyle(el).overflowX)

    // 1. Nothing pushes the page sideways.
    for (const el of [document.scrollingElement, document.getElementById('main'), dialog])
      if (el && el.scrollWidth > el.clientWidth) found.add(`the ${el === dialog ? 'dialog' : el.id || 'page'} scrolls sideways by ${el.scrollWidth - el.clientWidth} px`)

    for (const el of root.querySelectorAll<HTMLElement>('*')) {
      if (el.closest('svg, #tv-attr-logo, [inert]')) continue
      const own = [...el.childNodes].filter((n) => n.nodeType === 3 && n.textContent!.trim()).map((n) => n.textContent!.trim()).join(' ')
      const control = el.matches('button, a[href], input, select, textarea, summary, [role=button]')
      if ((!own && !control) || !shown(el)) continue
      const style = getComputedStyle(el)
      const r = el.getBoundingClientRect()
      const px = parseFloat(style.fontSize)

      // 2. Nothing stands outside the screen, unless a list or table there scrolls to it.
      if ((r.right > width + 1 || r.left < -1) && !ancestors(el).some((at) => at.id !== 'main' && at !== dialog && scrolls(at))) found.add(`off the screen: ${name(el)}`)

      if (own) {
        // 3. Text is readable at arm's length.
        if (px < 12 && !el.closest('[aria-hidden=true]')) found.add(`${px} px text: ${name(el)}`)
        // 4. A number is whole: half a price reads as another price.
        if (/\d/.test(own) && style.overflowX !== 'visible' && el.scrollWidth > el.clientWidth + 1 && !scrolls(el) && /[$%\d][\d.,]*\s*$|^[-+−$\d]/.test(own))
          found.add(`cut-off number: ${name(el)}`)
        // 5. Contrast (WCAG AA). Something switched off is meant to look it.
        const under = behind(el)
        if (under && !el.closest(':disabled, [aria-disabled=true], [aria-hidden=true]')) {
          const faded = ancestors(el).reduce((o, at) => o * Number(getComputedStyle(at).opacity), 1)
          const colour = rgba(style.color)
          const [a, b] = [light(over([colour[0], colour[1], colour[2], colour[3] * faded], under)), light(under)]
          const ratio = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05)
          const big = px >= 24 || (px >= 18.66 && Number(style.fontWeight) >= 700)
          if (ratio < (big ? 3 : 4.5) - 0.05) found.add(`contrast ${ratio.toFixed(1)}: ${name(el)}`)
        }
      }

      if (!control || el.matches(':disabled')) continue
      // 6. iOS zooms the page into a field whose text is under 16 px.
      if (el.matches('select, textarea, input:not([type=checkbox], [type=radio], [type=range], [type=file])') && px < 16) found.add(`${px} px field: ${name(el)}`)
      // 7. A thumb hits it: 40 px each way, counting a label around it or an invisible margin. Links in a sentence are exempt (WCAG 2.5.8).
      if (el.matches('a') && style.display.startsWith('inline') && el.closest('p, li, dd')) continue
      const area = el.closest('label') ?? el
      area.scrollIntoView({ block: 'center', inline: 'center' })
      const box = area.getBoundingClientRect()
      const hit = (dx: number, dy: number) => {
        const at = document.elementFromPoint(box.left + box.width / 2 + dx, box.top + box.height / 2 + dy)
        return !!at && (area.contains(at) || at.closest('label')?.control === el)
      }
      /** How far a finger may miss, along one axis. */
      const reach = (x: number, y: number) => {
        let n = 1
        for (const way of [-1, 1]) for (let d = 1; d < 40 && hit(way * d * x, way * d * y); d++) n++
        return n
      }
      if (!hit(0, 0)) found.add(`covered by something: ${name(el)}`)
      else if ((box.height < 39.5 && reach(0, 1) < 39) || (box.width < 39.5 && reach(1, 0) < 39)) found.add(`${Math.round(box.width)}×${Math.round(box.height)} target: ${name(el)}`)
    }

    // 8. At the end of the page the last words are above whatever is pinned to the bottom.
    const main = document.getElementById('main')
    if (main && !dialog) {
      main.scrollTo(0, main.scrollHeight)
      const last = [...main.querySelectorAll<HTMLElement>('p, a, button, td, li, h2, h3, span')]
        .filter((el) => shown(el) && el.textContent!.trim() && !ancestors(el).some((at) => /fixed|sticky/.test(getComputedStyle(at).position)))
        .sort((a, b) => b.getBoundingClientRect().bottom - a.getBoundingClientRect().bottom)[0]
      if (last) {
        const r = last.getBoundingClientRect()
        const at = document.elementFromPoint(r.left + Math.min(r.width / 2, 40), r.bottom - 2)
        const message = at?.closest('[role=status], [role=alert]') // it goes by itself
        if (at && !last.contains(at) && !at.contains(last) && !message) found.add(`hidden at the end of the page: ${name(last)} (under ${name(at)})`)
      }
      main.scrollTo(0, 0)
    }
    return [...found]
  })

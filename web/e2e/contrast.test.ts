import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// WCAG AA for small text: every text token on every surface it sits on, in both apps and both themes.
const css = { web: readFileSync('src/index.css', 'utf8'), admin: readFileSync('../admin/src/index.css', 'utf8') }

type Rgb = [number, number, number]
const rgb = (hex: string) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16)) as Rgb
const over = (top: Rgb, alpha: number, under: Rgb) => top.map((c, i) => c * alpha + under[i] * (1 - alpha)) as Rgb
const luminance = (c: Rgb) => {
  const [r, g, b] = c.map((v) => (v / 255 <= 0.04045 ? v / 255 / 12.92 : ((v / 255 + 0.055) / 1.055) ** 2.4))
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}
const contrast = (a: Rgb, b: Rgb) => {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return (hi + 0.05) / (lo + 0.05)
}

function tokens(sheet: string, block: string) {
  const start = sheet.indexOf(block)
  const body = sheet.slice(start, sheet.indexOf('}', start))
  return Object.fromEntries([...body.matchAll(/--([\w-]+): (#[0-9a-f]{6});/g)].map((m) => [m[1], rgb(m[2])]))
}

describe.each([
  ['web light', css.web, ':root {'],
  ['web dark', css.web, "\n[data-theme='dark'] {"],
  ['web dark, printed', css.web, "\n  [data-theme='dark'] {"],
  ['admin light', css.admin, ':root {'],
  ['admin dark', css.admin, "\n[data-theme='dark'] {"],
])('%s text tokens', (_, sheet, block) => {
  const t = tokens(sheet, block)
  const surfaces = ['bg', 'surface', 'surface-2', 'accent-soft'] as const

  it.each(['text', 'muted', 'accent-ink', 'up', 'down'])('--%s reads on every surface', (name) => {
    for (const s of surfaces) expect(contrast(t[name], t[s]), `--${name} on --${s}`).toBeGreaterThanOrEqual(4.5)
  })

  it.each(['up', 'down'])('--%s reads on its own 10% tint, as badges use it', (name) => {
    for (const s of ['bg', 'surface', 'surface-2'] as const)
      expect(contrast(t[name], over(t[name], 0.1, t[s])), `--${name} badge on --${s}`).toBeGreaterThanOrEqual(4.5)
  })

  it('counts and delete buttons read on solid --down', () => {
    expect(contrast(t.bg, t.down)).toBeGreaterThanOrEqual(4.5)
  })
})

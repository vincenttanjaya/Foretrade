import { readFileSync } from 'node:fs'
import { expect, it } from 'vitest'

const read = (path: string) => readFileSync(path, 'utf8')
const PACKAGES = 'node_modules/@fontsource-variable'

/** Each @font-face of a stylesheet: the file it loads and its declarations. */
const faces = (css: string) =>
  [...css.matchAll(/@font-face\s*\{([^}]*)\}/g)].map(([, body]) => ({
    file: /files\/([\w-]+\.woff2)/.exec(body)![1],
    family: /font-family:\s*'([^']+)'/.exec(body)![1],
    style: /font-style:\s*(\w+)/.exec(body)![1],
    display: /font-display:\s*(\w+)/.exec(body)![1],
    range: /unicode-range:\s*([^;]+)/.exec(body)![1].trim(),
  }))

it.each([
  ['Inter', 'inter', ['wght']],
  ['JetBrains Mono', 'jetbrains-mono', ['wght']],
  ['Newsreader', 'newsreader', ['opsz', 'opsz-italic']], // the optical-size axis, upright and italic
])('%s has every subset its package ships', (family, pkg, sheets) => {
  const ours = faces(read('src/fonts.css')).filter((f) => f.family === family)
  const theirs = sheets.flatMap((sheet) => faces(read(`${PACKAGES}/${pkg}/${sheet}.css`)))
  expect(ours).toEqual(theirs.map((f) => ({ ...f, family, display: 'swap' })))
})

it('carries each font’s copyright notice and licence', () => {
  const notice = read('public/font-licenses.txt')
  for (const pkg of ['inter', 'jetbrains-mono', 'newsreader']) {
    const [copyright, ...license] = read(`${PACKAGES}/${pkg}/LICENSE`).split('\n')
    expect(notice).toContain(/^Copyright .*?\(.*?\)/.exec(copyright)![0])
    expect(notice).toContain(license.join('\n').trim())
  }
})

it('index.html loads nothing from another origin', () => {
  const tags = read('index.html').replace(/data:[^"]*/g, '')
  expect(tags).not.toMatch(/(?:https?:)?\/\/[\w-]+\.\w/)
})

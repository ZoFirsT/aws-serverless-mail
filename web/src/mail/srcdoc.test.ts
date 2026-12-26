import { describe, expect, it } from 'vitest'
import { buildSrcdoc, hasRemoteContent } from './srcdoc'

function parse(srcdoc: string): Document {
  return new DOMParser().parseFromString(srcdoc, 'text/html')
}

function csp(doc: Document): string {
  return doc.querySelector('meta[http-equiv="Content-Security-Policy"]')?.getAttribute('content') ?? ''
}

describe('buildSrcdoc', () => {
  it('holds wide mail to the width of a phone', () => {
    const style = parse(buildSrcdoc({ html: '<table width="640"><tr><td>Hi</td></tr></table>' }, false)).querySelector('head style')

    const narrow = style?.textContent?.split('@media (max-width:600px)')[1]
    expect(narrow).toContain('*{max-width:100%}')
    expect(narrow).toContain('td,th{width:auto!important')
  })

  it('leaves what the sender made smaller than the screen as it is', () => {
    const style = parse(buildSrcdoc({ html: '<p>Hi</p>' }, false)).querySelector('head style')
    const narrow = style?.textContent?.split('@media (max-width:600px)')[1]

    // A smaller cap of the sender's own wins, a small table stays small, and a spacer stays thin.
    expect(narrow).not.toContain('*{max-width:100%!important')
    expect(narrow).toContain('[data-wide-cap]{max-width:100%!important}')
    // Not max-width, which only the marked elements get.
    expect(narrow).not.toMatch(/[;{]width:100%!important/)
    expect(narrow).toContain('table[data-fixed-width]{width:auto!important}')
    expect(style?.textContent).toContain('img[height="1"]{height:1px}')
    expect(narrow).toContain('img:not([height="1"]){height:auto!important}')
  })

  it.each([
    ['<table width="640"></table>', true],
    ['<table style="width:600px;max-width:100%"></table>', true],
    ['<table width="120"></table>', true],
    // Full width, or only capped: these already fit, and must keep filling their box.
    ['<table width="600" style="width:100%;max-width:600px"></table>', false],
    ['<table width="100%" style="max-width:600px"></table>', false],
    ['<table style="max-width:600px"></table>', false],
    ['<table></table>', false],
  ])('knows whether %s was set to a width of its own', (html, fixed) => {
    const table = parse(buildSrcdoc({ html }, false)).querySelector('table')

    expect(table?.hasAttribute('data-fixed-width')).toBe(fixed)
  })

  it.each([
    ['<div style="width:640px;max-width:640px"></div>', true],
    ['<div style="width:640px;max-width:none"></div>', true],
    ['<img style="max-width:600px">', true],
    ['<div style="max-width:200px"></div>', false],
    ['<div style="max-width:100%"></div>', false],
    ['<div style="width:640px"></div>', false],
  ])('knows whether the cap in %s could pass a narrow screen', (html, wide) => {
    const element = parse(buildSrcdoc({ html }, false)).body.firstElementChild

    expect(element?.hasAttribute('data-wide-cap')).toBe(wide)
  })

  it('blocks remote images, scripts and everything else by default', () => {
    const doc = parse(buildSrcdoc({ html: '<p>Hi <img src="https://tracker.example/p.gif"></p>' }, false))

    expect(csp(doc)).toBe(
      "default-src 'none'; img-src data: cid:; style-src 'unsafe-inline'; font-src data:; form-action 'none'; base-uri 'none'; frame-src 'none'",
    )
    expect(doc.body.textContent).toContain('Hi')
  })

  it('allows remote images only once the reader asks', () => {
    const doc = parse(buildSrcdoc({ html: '<p>Hi</p>' }, true))

    expect(csp(doc)).toContain('img-src data: cid: https:')
  })

  it('puts the links of inline images in place, and allows only their origin besides', () => {
    const html = '<img src="cid:logo@example.org"><img src="cid:gone@example.org"><img src="https://tracker.example/p.gif">'
    const link = 'https://mail-store.example/tmp/a?X-Amz-Signature=1&X-Amz-Expires=300'

    const doc = parse(buildSrcdoc({ html }, false, new Map([['logo@example.org', link]])))

    expect([...doc.querySelectorAll('img')].map((i) => i.getAttribute('src'))).toEqual([
      link,
      'cid:gone@example.org',
      'https://tracker.example/p.gif',
    ])
    expect(csp(doc)).toContain("img-src data: cid: https://mail-store.example;")
  })

  it('drops elements in the message that could change the policy, the base URL or navigation', () => {
    const srcdoc = buildSrcdoc(
      {
        html:
          '<p>x</p><meta http-equiv="Content-Security-Policy" content="img-src *">' +
          '<meta http-equiv="refresh" content="0;url=https://evil.example"><base href="https://evil.example/">' +
          '<link rel="stylesheet" href="https://evil.example/a.css"><script>alert(1)</script>' +
          '<img src="x.png" onerror="alert(1)"><form action="https://evil.example/f"><input name="p"></form>',
      },
      false,
    )

    const doc = parse(srcdoc)
    expect(doc.querySelectorAll('meta')).toHaveLength(2)
    expect(doc.querySelector('base, link, script, form, input')).toBeNull()
    expect(doc.querySelector('img')?.hasAttribute('onerror')).toBe(false)
    expect(srcdoc).not.toContain('evil.example')
  })

  it('opens links in a new tab without telling the site where they came from', () => {
    const doc = parse(buildSrcdoc({ html: '<a href="https://example.org/x">x</a>' }, false))

    const link = doc.querySelector('a')
    expect(link?.getAttribute('target')).toBe('_blank')
    expect(link?.getAttribute('rel')).toBe('noopener noreferrer')
  })

  it('drops image maps and makes SVG links open in a new tab too', () => {
    const doc = parse(
      buildSrcdoc({ html: '<map><area href="https://evil.example/a"></map><svg><a href="https://example.org/s"><text>s</text></a></svg>' }, false),
    )

    expect(doc.querySelector('area')).toBeNull()
    expect(doc.querySelector('svg a')?.getAttribute('target')).toBe('_blank')
  })

  it.each([
    ['<img src="https://t.example/p.gif">', true],
    ['<img src="//t.example/p.gif">', true],
    ['<img srcset="https://t.example/p.gif 2x">', true],
    ['<td style="background:url(https://t.example/bg.png)">', true],
    ['<td background="http://t.example/bg.png">', true],
    ['<img src="data:image/png;base64,AAAA"><a href="https://example.org">link</a>', false],
  ])('knows whether %s loads anything remote', (html, remote) => {
    expect(hasRemoteContent(html)).toBe(remote)
  })

  it('shows a plain-text message as escaped text', () => {
    const doc = parse(buildSrcdoc({ text: '<script>alert(1)</script>\nsecond line' }, false))

    expect(doc.querySelector('script')).toBeNull()
    expect(doc.querySelector('pre')?.textContent).toBe('<script>alert(1)</script>\nsecond line')
  })

  it('keeps the styles of the message', () => {
    const doc = parse(buildSrcdoc({ html: '<style>p{color:red}</style><p style="font-weight:bold">x</p>' }, false))

    expect(doc.body.querySelector('style')?.textContent).toBe('p{color:red}')
    expect(doc.querySelector('p')?.getAttribute('style')).toBe('font-weight:bold')
  })

  it('prefers HTML over text when a message has both', () => {
    const doc = parse(buildSrcdoc({ html: '<p>rich</p>', text: 'plain' }, false))

    expect(doc.body.textContent).toContain('rich')
    expect(doc.body.textContent).not.toContain('plain')
  })
})

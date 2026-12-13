import { describe, expect, it } from 'vitest'
import { buildSrcdoc } from './srcdoc'

function parse(srcdoc: string): Document {
  return new DOMParser().parseFromString(srcdoc, 'text/html')
}

function csp(doc: Document): string {
  return doc.querySelector('meta[http-equiv="Content-Security-Policy"]')?.getAttribute('content') ?? ''
}

describe('buildSrcdoc', () => {
  it('blocks remote images, scripts and everything else by default', () => {
    const doc = parse(buildSrcdoc({ html: '<p>Hi <img src="https://tracker.example/p.gif"></p>' }, false))

    expect(csp(doc)).toBe("default-src 'none'; img-src data: cid:; style-src 'unsafe-inline'; font-src data:")
    expect(doc.body.textContent).toContain('Hi')
  })

  it('allows remote images only once the reader asks', () => {
    const doc = parse(buildSrcdoc({ html: '<p>Hi</p>' }, true))

    expect(csp(doc)).toContain('img-src data: cid: https:')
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

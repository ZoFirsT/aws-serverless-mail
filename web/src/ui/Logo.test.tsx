import { render } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import favicon from '../../public/favicon.svg?raw'
import { indigo, neutral } from '../design/tokens'
import { Logo } from './Logo'

function mark(size?: number): SVGSVGElement {
  const { container } = render(<Logo size={size} />)
  return container.querySelector('svg')!
}

/** What the mark looks like: its box, and every shape with its geometry and colour. */
function drawing(svg: Element) {
  const shapes = [...svg.querySelectorAll('rect, path')].map((shape) =>
    ['width', 'height', 'rx', 'd', 'fill'].map((name) => shape.getAttribute(name)),
  )
  return { viewBox: svg.getAttribute('viewBox'), shapes }
}

describe('Logo', () => {
  it('draws two white stripes on the indigo tile', () => {
    const svg = mark()
    const paths = svg.querySelectorAll('path')

    expect(svg.querySelector('rect')).toHaveAttribute('fill', indigo.base)
    expect(paths).toHaveLength(1)
    expect(paths[0]).toHaveAttribute('fill', neutral[0])
    expect(paths[0]).not.toHaveAttribute('stroke')
    // One shape per stripe.
    expect(paths[0].getAttribute('d')?.match(/M/g)).toHaveLength(2)
  })

  it('is the same drawing as the favicon', () => {
    const icon = new DOMParser().parseFromString(favicon, 'image/svg+xml')

    expect(drawing(mark())).toEqual(drawing(icon.documentElement))
  })

  it('is decoration at the size asked for', () => {
    const svg = mark(36)

    expect(svg).toHaveAttribute('aria-hidden', 'true')
    expect(svg).toHaveAttribute('width', '36')
    expect(svg).toHaveAttribute('height', '36')
  })
})

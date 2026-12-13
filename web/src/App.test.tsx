import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import App from './App'

describe('App', () => {
  it('shows the product name as the main heading', () => {
    render(<App />)

    expect(screen.getByRole('heading', { level: 1, name: 'AWS Serverless Mail' })).toBeInTheDocument()
  })

  it('links to the roadmap so visitors know the project status', () => {
    render(<App />)

    expect(screen.getByRole('link', { name: /roadmap/i })).toHaveAttribute(
      'href',
      'https://github.com/ZoFirsT/aws-serverless-mail/milestones',
    )
  })
})

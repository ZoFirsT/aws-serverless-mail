import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
// With the optical size axis: large titles take Inter's display shapes.
import '@fontsource-variable/inter/opsz.css'
import '@fontsource-variable/noto-sans-thai/wght.css'
import './index.css'
import App from './App.tsx'
import { boot } from './boot.ts'

const root = document.getElementById('root')
if (!root) {
  throw new Error('index.html has no #root element')
}
createRoot(root).render(
  <StrictMode>
    <App boot={boot} />
  </StrictMode>,
)

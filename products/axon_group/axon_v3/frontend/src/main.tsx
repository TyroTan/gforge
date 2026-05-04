import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './index.css'
import App from './App.tsx'

// Standalone mode: mount to #root when running via npm run dev / ./dev.sh.
// When loaded as a lazy module by the shell, document.getElementById('root')
// returns null (shell owns the root) and this block is skipped.
const root = document.getElementById('root')
if (root) {
  createRoot(root).render(
    <StrictMode>
      <App />
    </StrictMode>,
  )
}

export { default } from './App'

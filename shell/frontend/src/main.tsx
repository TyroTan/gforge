import * as React from 'react'
import * as ReactJSX from 'react/jsx-runtime'
import * as ReactDOM from 'react-dom/client'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './index.css'
import { ShellApp } from './ShellApp'

// Expose React on globalThis so lazy-loaded product bundles that use CJS
// require('react') can get the same instance via the banner require-shim.
;(globalThis as any).__REACT__            = React
;(globalThis as any).__REACT_JSX__        = ReactJSX
;(globalThis as any).__REACT_DOM_CLIENT__ = ReactDOM

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <ShellApp />
  </StrictMode>,
)

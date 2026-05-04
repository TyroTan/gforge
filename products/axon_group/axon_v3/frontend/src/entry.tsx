// Library entry — re-exports App for shell's React.lazy federation.
// The shell imports this file as: React.lazy(() => import('/assets/products/axon_v3.js'))
import './index.css'
console.log('[axon_v3] build', __BUILD_ID__)
export { default } from './App'

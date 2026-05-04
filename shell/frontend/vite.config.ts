import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// Shell is always pre-built and tiny (~10kb).
// It is the trust boundary — the only artifact that must never lazy-load.
export default defineConfig({
  base: '/shell/',
  plugins: [react()],
  server: {
    port: 5176,
    proxy: {
      '/api': { target: 'http://localhost:3456', changeOrigin: true },
      '/assets': { target: 'http://localhost:3456', changeOrigin: true },
      '/launch': { target: 'http://localhost:3456', changeOrigin: true },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    rollupOptions: {
      external: ['react', 'react/jsx-runtime', 'react-dom', 'react-dom/client'],
    },
  },
})

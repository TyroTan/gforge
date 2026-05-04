import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import cssInjectedByJs from 'vite-plugin-css-injected-by-js'
import path from 'path'

// Library build — outputs a single ES module bundle loaded by the shell via React.lazy.
// Standalone dev (npm run dev) still works: Vite serves the standalone index.html
// which mounts the app directly via main.tsx (dual-mode entry pattern).
export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
    cssInjectedByJs(),
  ],
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
  server: {
    port: 5177,
    proxy: {
      '/api': {
        target: 'http://localhost:3459',
        changeOrigin: true,
      },
    },
  },
  define: {
    'process.env.NODE_ENV': JSON.stringify('production'),
    global: 'globalThis',
    __BUILD_ID__: JSON.stringify(new Date().toISOString()),
  },
  build: {
    lib: {
      entry: path.resolve(__dirname, 'src/entry.tsx'),
      formats: ['es'],
      fileName: () => 'axon_v3.js',
    },
    rollupOptions: {
      external: ['react', 'react/jsx-runtime', 'react-dom', 'react-dom/client'],
      output: {
        banner: 'if(typeof globalThis.process==="undefined")globalThis.process={env:{NODE_ENV:"production"},browser:true,versions:{}};var require=function(id){var m={"react":globalThis.__REACT__,"react/jsx-runtime":globalThis.__REACT_JSX__,"react-dom/client":globalThis.__REACT_DOM_CLIENT__,"react-dom":globalThis.__REACT_DOM_CLIENT__};var r=m[id];if(r)return r;throw new Error("Product bundle: cannot require "+id);};',
      },
    },
    outDir: 'dist',
    emptyOutDir: true,
  },
})

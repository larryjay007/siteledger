import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// https://vite.dev/config/
export default defineConfig({
  plugins: [react()],
  server: {
    // In development the page is served by Vite on port 5173 and the API by Go on 8080.
    // Browsers block a page from calling a different origin unless the server opts in
    // (CORS). Proxying "/api" through Vite makes both look like one origin, so no CORS
    // configuration is needed and the code calls plain "/api/..." paths everywhere.
    proxy: {
      '/api': 'http://localhost:8080',
    },
  },
})

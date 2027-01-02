import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  plugins: [vue()],
  test: {
    environment: 'jsdom',
    include: ['tests/unit/**/*.spec.js'],
    globals: true,
  },
  resolve: {
    alias: {
      'corteza-webapp-admin': new URL('.', import.meta.url).pathname,
    },
  },
})

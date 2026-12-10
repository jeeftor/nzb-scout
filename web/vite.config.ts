import { readFileSync } from 'node:fs';
import { readFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import { defineConfig } from 'vite';

const userscript = readFileSync(new URL('./abook.user.js', import.meta.url), 'utf8');
const userscriptVersion = /^\/\/ @version\s+(\d+\.\d+\.\d+)$/m.exec(userscript)?.[1];

export default defineConfig({
  define: { 'import.meta.env.NZBSCOUT_USERSCRIPT_VERSION': JSON.stringify(userscriptVersion ?? '') },
  plugins: [svelte(), {
    name: 'additional-runtime-licenses',
    apply: 'build',
    async generateBundle() {
      for (const family of ['archivo', 'martian-mono']) {
        const source = await readFile(new URL(`./node_modules/@fontsource-variable/${family}/LICENSE`, import.meta.url), 'utf8');
        this.emitFile({ type: 'asset', fileName: `assets/${family}-OFL.txt`, source });
      }
      // Vite adds its module preload helper as a virtual module.
      const source = await readFile(new URL('./node_modules/vite/LICENSE.md', import.meta.url), 'utf8');
      this.emitFile({ type: 'asset', fileName: 'assets/licenses/vite-LICENSE.md', source });
    },
  }],
  server: {
    host: '127.0.0.1',
    proxy: {
      '/api': 'http://127.0.0.1:8080',
      '/version': 'http://127.0.0.1:8080',
      '/readyz': 'http://127.0.0.1:8080',
    },
    fs: { allow: [fileURLToPath(new URL('.', import.meta.url)), fileURLToPath(new URL('../assets', import.meta.url)), fileURLToPath(new URL('../docs/images', import.meta.url))] },
  },
  build: {
    assetsInlineLimit: 0,
    license: { fileName: 'assets/licenses/bundled-dependencies.md' },
  },
});

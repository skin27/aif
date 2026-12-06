import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import process from 'node:process';
import { defineConfig } from 'vitest/config';

// Where `npm run dev` sends /api. The Factory serves the built page and the
// API from one origin; in development Vite stands in for the page.
const api = process.env.AIF_API ?? 'http://127.0.0.1:8080';

export default defineConfig({
	plugins: [
		sveltekit({
			// A single-page app: no server rendering, every route falls back to
			// index.html, which the Factory serves from /.
			adapter: adapter({ pages: 'build', assets: 'build', fallback: 'index.html' })
		})
	],
	// The layout worker is a module: ELK is loaded into it, never into the page.
	worker: { format: 'es' },
	server: {
		proxy: {
			// The sign-in: a page navigates to /auth/login, and the Factory sends it back.
			'/auth': { target: api, changeOrigin: true },
			'/api': {
				target: api,
				changeOrigin: true,
				// When the Factory's side of a response breaks off (a stream of
				// /api/events whose Factory died), break off the browser's side
				// too. The proxy would otherwise hold it open, and the page would
				// show a dead Factory as live.
				configure(proxy) {
					proxy.on('proxyRes', (proxyRes, _req, res) => {
						proxyRes.on('close', () => {
							if (!proxyRes.complete) res.destroy();
						});
					});
				}
			}
		}
	},
	// Vitest runs in Node; this makes it load the browser build of Svelte, so
	// runes in .svelte.ts modules behave as they do in the page.
	resolve: process.env.VITEST ? { conditions: ['browser'] } : undefined,
	test: {
		environment: 'node',
		include: ['src/**/*.test.ts', 'mock/**/*.test.ts']
	}
});

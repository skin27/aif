import { defineConfig } from '@playwright/test';
import process from 'node:process';

// By default the run starts the mock Factory, which also serves the built
// app, and tests against that. With AIF_BASE_URL it starts nothing and tests
// against that URL: the real Factory. Specs that need the mock's hooks skip
// themselves then.
const external = process.env.AIF_BASE_URL;
const port = Number(process.env.AIF_E2E_PORT ?? 43117);
const local = `http://127.0.0.1:${port}`;

export default defineConfig({
	testDir: 'e2e',
	outputDir: 'test-results',
	// The specs share one fleet: one at a time.
	fullyParallel: false,
	workers: 1,
	forbidOnly: Boolean(process.env.CI),
	reporter: [['list']],
	timeout: 45_000,
	expect: { timeout: 10_000 },
	use: {
		baseURL: external ?? local,
		// The Edge that is installed; no browser is downloaded.
		channel: 'msedge',
		viewport: { width: 1440, height: 900 },
		trace: 'retain-on-failure'
	},
	webServer: external
		? undefined
		: {
				command: `npm run build && node mock/server.mjs --static build --port ${port}`,
				url: `${local}/api/health`,
				reuseExistingServer: false,
				timeout: 120_000
			}
});

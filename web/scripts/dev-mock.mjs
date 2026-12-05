// `npm run dev:mock`: the mock Factory and the Vite dev server together.
// The mock takes a free port (or MOCK_PORT), and Vite proxies /api to it.

import process from 'node:process';
import { createMock } from '../mock/server.mjs';

const mock = createMock();
const { url } = await mock.listen(Number(process.env.MOCK_PORT ?? 0));
console.log(`aif mock: ${url}  (test hooks at ${url}/__mock)`);

// vite.config.ts reads this when it is loaded, below.
process.env.AIF_API = url;

const { createServer } = await import('vite');
const vite = await createServer();
await vite.listen();
vite.printUrls();

let closing = false;
async function close() {
	if (closing) return;
	closing = true;
	await Promise.allSettled([vite.close(), mock.close()]);
	process.exit(0);
}
process.on('SIGINT', close);
process.on('SIGTERM', close);

// The layout worker: ELK runs here, off the page's thread. It takes
// `{id, graph}` and answers `{id, graph}` laid out, or `{id, error}`.

import ELK from 'elkjs/lib/elk.bundled.js';
import type { ElkNode } from 'elkjs/lib/elk-api.js';

const elk = new ELK();

self.addEventListener('message', (event: MessageEvent<{ id: number; graph: ElkNode }>) => {
	const { id, graph } = event.data;
	elk.layout(graph).then(
		(laidOut) => self.postMessage({ id, graph: laidOut }),
		(error: unknown) => self.postMessage({ id, error: error instanceof Error ? error.message : String(error) })
	);
});

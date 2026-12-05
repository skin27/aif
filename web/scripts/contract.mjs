// Reads api/openapi.yaml for the tools of web/: the type generator and the
// test that checks the mock against the contract.
//
// AIF_OPENAPI overrides the path of the contract (default ../api/openapi.yaml,
// from web/).

import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const web = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

/** The absolute path of the contract. */
export const contractFile = path.resolve(web, process.env.AIF_OPENAPI ?? '../api/openapi.yaml');

/**
 * The text of the contract, as it is, with line endings normalised to "\n".
 * @returns {{ file: string, text: string }}
 */
export function readContract() {
	const text = readFileSync(contractFile, 'utf8').replace(/\r\n/g, '\n');
	return { file: contractFile, text };
}

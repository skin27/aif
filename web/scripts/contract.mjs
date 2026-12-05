// Reads api/openapi.yaml for the tools of web/: the type generator and the
// test that checks the mock against the contract.
//
// AIF_OPENAPI overrides the path of the contract (default ../api/openapi.yaml,
// from web/).
//
// The contract is not web's to change. When it has a known defect that stops
// it from parsing, the defect is repaired here, in memory only, and the
// repair is reported on stderr every time. Each repair is an exact text
// replacement: once the contract is fixed the text no longer occurs and the
// repair does nothing, and it can be deleted.

import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const web = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

/** Known defects of the contract, with the text that fixes them. */
const REPAIRS = [
	{
		// A plain YAML scalar cannot hold ": ". Quoted, it means what was meant,
		// and the generated types are the same as from a fixed contract.
		why: 'line "Instance.description" is not valid YAML (a plain scalar holds ": ")',
		find: 'description: One runtime process (later: one pod) of the integration.\n',
		replace: 'description: "One runtime process (later: one pod) of the integration."\n'
	}
];

/** The absolute path of the contract. */
export const contractFile = path.resolve(web, process.env.AIF_OPENAPI ?? '../api/openapi.yaml');

/**
 * The text of the contract, with known defects repaired. Line endings are
 * normalised to "\n".
 * @returns {{ file: string, text: string, repaired: string[] }}
 */
export function readContract() {
	let text = readFileSync(contractFile, 'utf8').replace(/\r\n/g, '\n');
	const repaired = [];
	for (const repair of REPAIRS) {
		if (!text.includes(repair.find)) continue;
		text = text.replace(repair.find, repair.replace);
		repaired.push(repair.why);
	}
	for (const why of repaired) {
		console.warn(`contract: repaired in memory, fix it in api/openapi.yaml: ${why}`);
	}
	return { file: contractFile, text, repaired };
}

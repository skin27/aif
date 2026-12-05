// Generates src/lib/api/schema.d.ts from the contract, or with --check
// verifies that the committed file is what the contract generates now.
//
//   node scripts/api-types.mjs           write the file
//   node scripts/api-types.mjs --check   exit 1 when it is out of date
//
// AIF_OPENAPI overrides the path of the contract (default ../api/openapi.yaml).

import { readFile, writeFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import path from 'node:path';
import process from 'node:process';
import openapiTS, { astToString } from 'openapi-typescript';
import { contractFile, readContract } from './contract.mjs';

const web = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const target = path.join(web, 'src/lib/api/schema.d.ts');
const check = process.argv.includes('--check');

const banner = `/**
 * Generated from api/openapi.yaml by \`npm run gen:api\`. Do not edit:
 * change the contract and generate again.
 */

`;

/** Line endings differ per checkout; the content is what counts. */
const normalise = (text) => text.replace(/\r\n/g, '\n');

let generated;
try {
	const ast = await openapiTS(readContract().text, { silent: true });
	generated = banner + astToString(ast);
} catch (error) {
	const reason = error instanceof Error ? error.message : String(error);
	console.error(`api-types: cannot read the contract ${contractFile}\n  ${reason}`);
	process.exit(1);
}

if (!check) {
	await writeFile(target, generated, 'utf8');
	console.log(`api-types: wrote ${path.relative(web, target)}`);
	process.exit(0);
}

let committed = '';
try {
	committed = await readFile(target, 'utf8');
} catch {
	// reported below as out of date
}

if (normalise(committed) !== normalise(generated)) {
	console.error(
		`api-types: ${path.relative(web, target)} is out of date with the contract.\n` +
			'  Run `npm run gen:api` and commit the result.'
	);
	process.exit(1);
}
console.log('api-types: the generated types match the contract');

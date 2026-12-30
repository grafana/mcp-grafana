import { fetchRenderer } from '../scripts/renderer.mjs';

export default async function setup() {
  await fetchRenderer({ metadataOnly: true });
}

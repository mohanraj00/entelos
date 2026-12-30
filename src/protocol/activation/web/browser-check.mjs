import {loadConsumerVerifier} from './entelos-consumer.mjs';
const result = {cases: [], errors: []};
try {
  const vectors = await (await fetch('/consumer-cases.json')).json();
  const module = await (await fetch('/module.wasm')).arrayBuffer();
  const check = await loadConsumerVerifier(module);
  for (const item of vectors.cases) {
    result.cases.push({name: item.name, actual: check(item.input)});
  }
} catch (error) {
  result.errors.push(String(error));
}
await fetch('/result', {method: 'POST', body: JSON.stringify(result)});

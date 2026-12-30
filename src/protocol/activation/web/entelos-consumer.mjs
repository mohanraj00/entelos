// Initialize the local Go WASM verifier from the bytes supplied by the
// application. Load the matching Go wasm_exec.js before calling this once.
// A check reads only the supplied input and makes no network call.
export async function loadConsumerVerifier(moduleBytes) {
  const go = new globalThis.Go();
  const {instance} = await WebAssembly.instantiate(moduleBytes, go.importObject);
  let signalReady;
  const ready = new Promise(resolve => { signalReady = resolve; });
  globalThis.entelosConsumerReady = signalReady;
  const stopped = go.run(instance).then(() => { throw new Error('consumer verifier stopped'); });
  await Promise.race([ready, stopped]);
  const check = globalThis.entelosCheckPublished;
  if (typeof check !== 'function') throw new Error('consumer verifier unavailable');
  return function checkPublished(input) {
    const result = check(JSON.stringify(input));
    if (typeof result !== 'string') throw new TypeError('invalid consumer verifier input');
    return JSON.parse(result);
  };
}
